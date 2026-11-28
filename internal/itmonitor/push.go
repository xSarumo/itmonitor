package itmonitor

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/jwt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"
)

type pushDevice struct {
	Token     string               `json:"token"`
	Since     time.Time            `json:"since"`
	Delivered map[string]time.Time `json:"delivered"`
}
type pushStore struct {
	mu             sync.Mutex
	devices        map[string]pushDevice
	path, endpoint string
	client         *http.Client
}

var firebaseID = regexp.MustCompile(`^[a-z][a-z0-9-]{3,62}$`)
var deviceID = regexp.MustCompile(`^[a-f0-9]{32}$`)

func openPush(c config, mode string) (*pushStore, error) {
	raw, e := base64.StdEncoding.DecodeString(c.firebase)
	if e != nil {
		return nil, errors.New("проверьте FCM_SERVICE_ACCOUNT_B64")
	}
	var key struct {
		Type         string
		Project      string `json:"project_id"`
		TokenURL     string `json:"token_uri"`
		ClientEmail  string `json:"client_email"`
		PrivateKey   string `json:"private_key"`
		PrivateKeyID string `json:"private_key_id"`
	}
	if json.Unmarshal(raw, &key) != nil || key.Type != "service_account" || !firebaseID.MatchString(key.Project) || key.TokenURL != "https://oauth2.googleapis.com/token" {
		return nil, errors.New("нужен ключ сервисного аккаунта Firebase")
	}
	if key.ClientEmail == "" || key.PrivateKey == "" {
		return nil, errors.New("некорректный ключ Firebase")
	}
	oauth := &jwt.Config{Email: key.ClientEmail, PrivateKey: []byte(key.PrivateKey), PrivateKeyID: key.PrivateKeyID, TokenURL: key.TokenURL, Scopes: []string{"https://www.googleapis.com/auth/firebase.messaging"}}
	p := &pushStore{devices: map[string]pushDevice{}, path: filepath.Join(c.dataDir, mode+"-push.json"), endpoint: "https://fcm.googleapis.com/v1/projects/" + key.Project + "/messages:send", client: oauth.Client(context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Timeout: 10 * time.Second}))}
	p.client.Timeout = 10 * time.Second
	raw, e = os.ReadFile(p.path)
	if errors.Is(e, os.ErrNotExist) {
		return p, nil
	}
	if e != nil {
		return nil, e
	}
	if e = json.Unmarshal(raw, &p.devices); e != nil {
		return nil, e
	}
	if p.devices == nil {
		p.devices = map[string]pushDevice{}
	}
	return p, nil
}
func (p *pushStore) write() error {
	b, e := json.Marshal(p.devices)
	if e == nil {
		e = atomicWrite(p.path, b)
	}
	if e != nil {
		return errors.New("не удалось сохранить настройки уведомлений")
	}
	return nil
}
func (p *pushStore) register(id, token string, remove bool) error {
	if !deviceID.MatchString(id) || (!remove && !validToken(token)) || len(token) > 2048 {
		return errors.New("неверная регистрация push")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	old, exists := p.devices[id]
	if remove {
		if !exists {
			return nil
		}
		delete(p.devices, id)
	} else {
		if exists && old.Token == token {
			return nil
		}
		if !exists && len(p.devices) >= 20 {
			return errors.New("достигнут лимит устройств")
		}
		next := old
		next.Token = token
		if !exists {
			next.Since = time.Now()
			next.Delivered = map[string]time.Time{}
		}
		p.devices[id] = next
	}
	if e := p.write(); e != nil {
		if exists {
			p.devices[id] = old
		} else {
			delete(p.devices, id)
		}
		return e
	}
	return nil
}
func (p *pushStore) send(ctx context.Context, token, title, body string, w Watch, phase string) (bool, error) {
	payload := map[string]any{"message": map[string]any{"token": token, "notification": map[string]string{"title": title, "body": body}, "data": map[string]string{"id": w.ID, "phase": phase, "cycle": strconv.Itoa(w.Cycle)}, "android": map[string]any{"priority": "high", "ttl": "300s", "notification": map[string]string{"tag": w.ID, "channel_id": "itmonitor_alerts"}}, "apns": map[string]any{"headers": map[string]string{"apns-priority": "10", "apns-expiration": strconv.FormatInt(time.Now().Add(5*time.Minute).Unix(), 10)}, "payload": map[string]any{"aps": map[string]string{"sound": "default"}}}}}
	raw, _ := json.Marshal(payload)
	req, e := http.NewRequestWithContext(ctx, "POST", p.endpoint, bytes.NewReader(raw))
	if e != nil {
		return false, errors.New("неверный адрес Firebase")
	}
	req.Header.Set("Content-Type", "application/json")
	r, e := p.client.Do(req)
	if e != nil {
		return false, errors.New("Firebase временно недоступен")
	}
	defer r.Body.Close()
	if r.StatusCode == 200 {
		return false, nil
	}
	b, _ := io.ReadAll(io.LimitReader(r.Body, 8192))
	if r.StatusCode == 404 && bytes.Contains(b, []byte(`"UNREGISTERED"`)) {
		return true, nil
	}
	return false, fmt.Errorf("FCM HTTP %d", r.StatusCode)
}
func (p *pushStore) deliver(ctx context.Context, a *app) error {
	p.mu.Lock()
	ids := make(map[string]string, len(p.devices))
	for k, v := range p.devices {
		ids[k] = v.Token
	}
	p.mu.Unlock()
	var deliveryError error
	for _, w := range a.s.list() {
		if (w.Phase != found && w.Phase != asking) || time.Since(w.FoundAt) > 24*time.Hour {
			continue
		}
		prefix := w.ID + "/" + strconv.Itoa(w.Cycle) + "/"
		for id, token := range ids {
			p.mu.Lock()
			d := p.devices[id]
			sent := d.Delivered[prefix+found]
			asked := d.Delivered[prefix+asking]
			p.mu.Unlock()
			if d.Token != token || d.Since.After(w.FoundAt) {
				continue
			}
			phase, title := found, "Появилось место!"
			if !sent.IsZero() {
				if w.Phase != asking || !asked.IsZero() || time.Since(sent) < followupDelay {
					continue
				}
				phase, title = asking, "Успел записаться?"
			}
			drop, e := p.send(ctx, token, title, label(w.Lesson), w, phase)
			if e != nil {
				deliveryError = e
				continue
			}
			p.mu.Lock()
			current := p.devices[id]
			if current.Token == token {
				if drop {
					delete(p.devices, id)
				} else {
					if current.Delivered == nil {
						current.Delivered = map[string]time.Time{}
					}
					for key, t := range current.Delivered {
						if time.Since(t) > 48*time.Hour {
							delete(current.Delivered, key)
						}
					}
					current.Delivered[prefix+phase] = time.Now()
					p.devices[id] = current
				}
				if e = p.write(); e != nil {
					deliveryError = e
				}
			}
			p.mu.Unlock()
		}
	}
	return deliveryError
}
func (p *pushStore) run(ctx context.Context, a *app) {
	for ctx.Err() == nil {
		wait := time.Second
		if e := p.deliver(ctx, a); e != nil {
			log.Print(e)
			wait = 15 * time.Second
		}
		sleep(ctx, wait)
	}
}
