package itmonitor

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type widgetSnapshot struct {
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	Phase   string `json:"phase"`
	Count   int    `json:"count"`
	Checked string `json:"checked"`
	Demo    bool   `json:"demo"`
}

func (a *app) widgetToken() string {
	if a.c.password == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(a.c.password))
	mac.Write([]byte("itmonitor/widget/read/v1"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func (a *app) widget() widgetSnapshot {
	out := widgetSnapshot{Title: "Нет активных подписок", Detail: "Выберите занятие в приложении", Phase: "idle", Demo: a.c.demo}
	priority := map[string]int{watching: 1, found: 2, asking: 3}
	var top *Watch
	checks := a.status()
	for _, w := range a.s.list() {
		if priority[w.Phase] == 0 {
			continue
		}
		out.Count++
		if top == nil || priority[w.Phase] > priority[top.Phase] || (priority[w.Phase] == priority[top.Phase] && w.Lesson.Begins.Before(top.Lesson.Begins)) {
			chosen := w
			top = &chosen
		}
	}
	if top != nil {
		l := top.Lesson
		out.Title = l.Name
		out.Detail = l.Day + " · " + l.Start + " · " + l.Room
		out.Phase = top.Phase
		if c, ok := checks[l.Day]; ok {
			out.Checked = c.At.UTC().Format(time.RFC3339)
			if c.Error != "" && top.Phase == watching {
				out.Phase = "error"
			}
		} else if !top.FoundAt.IsZero() {
			out.Checked = top.FoundAt.UTC().Format(time.RFC3339)
		}
	}
	return out
}

type MobileRequest struct {
	Mode      string          `json:"mode"`
	Origin    string          `json:"origin"`
	Password  string          `json:"password"`
	Directory string          `json:"directory"`
	Op        string          `json:"op"`
	Day       string          `json:"day"`
	Sport     string          `json:"sport"`
	Body      json.RawMessage `json:"body"`
}

var mobileHTTP = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
var embedded struct {
	sync.Mutex
	handler http.Handler
	dir     string
}

func demoHandler(dir string) (http.Handler, error) {
	embedded.Lock()
	defer embedded.Unlock()
	if !filepath.IsAbs(dir) {
		return nil, errors.New("нужен каталог приложения")
	}
	if embedded.handler != nil {
		if embedded.dir != dir {
			return nil, errors.New("деморежим уже открыт")
		}
		return embedded.handler, nil
	}
	s, e := openStore(filepath.Join(dir, "demo-watches.json"))
	if e != nil {
		return nil, errors.New("не удалось открыть подписки")
	}
	a := &app{c: config{demo: true, buildingName: "Вяземский переулок"}, src: &demoSource{opened: map[string]bool{}}, s: s, checks: map[string]checkStatus{}}
	embedded.handler = a.routes()
	embedded.dir = dir
	go a.monitor(context.Background())
	return embedded.handler, nil
}

var phoneApps = struct {
	sync.Mutex
	apps map[string]*app
}{apps: make(map[string]*app)}
var tickMu sync.Mutex

func phoneApp(dir string) (*app, error) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("нужен каталог приложения")
	}
	dir = filepath.Clean(dir)
	phoneApps.Lock()
	defer phoneApps.Unlock()
	if a := phoneApps.apps[dir]; a != nil {
		return a, nil
	}
	store, err := openStore(filepath.Join(dir, "phone-watches.json"))
	if err != nil {
		return nil, err
	}
	c := config{building: "5", buildingName: "Вяземский переулок", envPath: filepath.Join(dir, "phone.env")}
	raw, err := os.ReadFile(c.envPath)
	if errors.Is(err, os.ErrNotExist) {
		err = atomicWrite(c.envPath, []byte("REFRESH_TOKEN=\n"))
	}
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if token, ok := strings.CutPrefix(line, "REFRESH_TOKEN="); ok {
			c.refresh = token
			break
		}
	}
	a := &app{c: c, s: store, src: newLive(c), checks: make(map[string]checkStatus)}
	phoneApps.apps[dir] = a
	return a, nil
}

func MobileCall(in MobileRequest) (json.RawMessage, error) {
	if in.Op == "phone-tick" {
		if in.Mode != "phone" || in.Origin != "" {
			return nil, errors.New("операция доступна на телефоне")
		}
		a, err := phoneApp(in.Directory)
		if err != nil {
			return nil, err
		}
		tickMu.Lock()
		defer tickMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		a.tick(ctx, time.Now())
		return json.Marshal(struct {
			Widget  widgetSnapshot `json:"widget"`
			Watches []Watch        `json:"watches"`
		}{a.widget(), a.s.list()})
	}
	method := "GET"
	switch in.Op {
	case "state", "lessons", "sports", "widget", "widget-access":
	case "login", "subscribe", "answer", "remove", "demo-open", "push-register", "push-remove":
		method = "POST"
	default:
		return nil, errors.New("неизвестная операция")
	}
	var base string
	if in.Origin == "" {
		base = "http://localhost"
	} else {
		u, e := url.Parse(in.Origin)
		if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
			return nil, errors.New("укажите HTTPS-адрес своего сервера без пути")
		}
		base = "https://" + u.Host
	}
	endpoint := base + "/api/" + in.Op
	if in.Op == "lessons" {
		query := url.Values{"day": {in.Day}}
		if in.Sport != "" {
			query.Set("sport", in.Sport)
		}
		endpoint += "?" + query.Encode()
	}
	req, e := http.NewRequest(method, endpoint, bytes.NewReader(in.Body))
	if e != nil {
		return nil, errors.New("некорректный запрос")
	}
	req.Header.Set("Content-Type", "application/json")
	var resp *http.Response
	if in.Origin == "" {
		var h http.Handler
		var e error
		if in.Mode == "phone" {
			var a *app
			a, e = phoneApp(in.Directory)
			if e == nil {
				h = a.routes()
			}
		} else {
			h, e = demoHandler(in.Directory)
		}
		if e != nil {
			return nil, e
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		resp = rec.Result()
	} else {
		req.SetBasicAuth("sport", in.Password)
		resp, e = mobileHTTP.Do(req)
		if e != nil {
			return nil, errors.New("нет связи с сервером. Проверьте адрес и сеть")
		}
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if e != nil {
		return nil, errors.New("не удалось прочитать ответ")
	}
	if resp.StatusCode == 401 {
		return nil, errors.New("сервер отклонил пароль")
	}
	if resp.StatusCode != 200 {
		var v struct{ Error string }
		if json.Unmarshal(b, &v) == nil && v.Error != "" {
			return nil, errors.New(v.Error)
		}
		return nil, errors.New("сервер вернул ошибку")
	}
	if !json.Valid(b) {
		return nil, errors.New("сервер вернул неизвестный ответ")
	}
	return b, nil
}
