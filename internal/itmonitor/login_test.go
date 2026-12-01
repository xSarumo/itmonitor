package itmonitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func loginApp(t *testing.T) (*app, *live) {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	sample, e := os.ReadFile("../../config.example")
	if e != nil {
		t.Fatal(e)
	}
	cfg := strings.NewReplacer("DEMO_MODE=true", "DEMO_MODE=false", "WEB_PASSWORD=", "WEB_PASSWORD=test-web-password", "REFRESH_TOKEN=\n", "").Replace(string(sample))
	if e = os.WriteFile(path, []byte(cfg), 0600); e != nil {
		t.Fatal(e)
	}
	c, e := loadConfig(path)
	if e != nil {
		t.Fatal(e)
	}
	a := demoApp(t)
	a.c = c
	a.c.chat = 100
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.FormValue("client_id") != "student-personal-cabinet" {
			t.Error("unexpected token request")
		}
		switch r.FormValue("refresh_token") {
		case "test-candidate":
			fmt.Fprint(w, `{"access_token":"test-access","refresh_token":"test-rotated","expires_in":300}`)
		case "test-replacement":
			fmt.Fprint(w, `{"access_token":"test-other-access","expires_in":300}`)
		default:
			http.Error(w, "expired", 400)
		}
	}))
	t.Cleanup(srv.Close)
	provider := newLive(c)
	provider.tokenURL = srv.URL
	a.src = provider
	return a, provider
}

func TestLoginFromWebsite(t *testing.T) {
	a, provider := loginApp(t)
	handle := func(method, path, body, origin string, auth bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://localhost/api/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		if auth {
			req.SetBasicAuth("sport", a.c.password)
		}
		w := httptest.NewRecorder()
		a.routes().ServeHTTP(w, req)
		return w
	}
	state := func(want bool) {
		t.Helper()
		w := handle("GET", "state", "", "", true)
		var v struct {
			NeedsToken bool `json:"needsToken"`
		}
		if json.Unmarshal(w.Body.Bytes(), &v) != nil || w.Code != 200 || v.NeedsToken != want || strings.Contains(w.Body.String(), "test-") {
			t.Fatal("wrong or sensitive account status")
		}
	}
	state(true)
	candidate := `{"refreshToken":"test-candidate"}`
	for _, tc := range []struct {
		body, origin string
		auth         bool
		code         int
	}{
		{candidate, "", false, 401}, {candidate, "https://elsewhere.example", true, 403},
		{`{"refreshToken":"bad\nvalue"}`, "", true, 422}, {candidate, "http://localhost", true, 200},
		{`{"refreshToken":"test-invalid"}`, "", true, 422},
	} {
		w := handle("POST", "login", tc.body, tc.origin, tc.auth)
		if w.Code != tc.code || strings.Contains(w.Body.String(), "test-") {
			t.Fatalf("unexpected login response %d", w.Code)
		}
	}
	state(false)
	c, e := loadConfig(a.c.envPath)
	if e != nil || c.refresh != "test-rotated" || provider.access != "test-access" || newLive(c).needsToken.Load() {
		t.Fatal("rejected replacement overwrote valid credentials or restart lost them")
	}
	provider.expires = time.Now().Add(-time.Minute)
	if e = provider.credentials(context.Background()); e != errRejectedToken {
		t.Fatalf("wanted rejection, got %v", e)
	}
	state(true)
	w := handle("POST", "login", `{"refreshToken":"test-replacement"}`, "", true)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	state(false)
	c, e = loadConfig(a.c.envPath)
	if e != nil || c.refresh != "test-replacement" {
		t.Fatal("missing nonrotating token")
	}
}

func TestLoginFromPrivateTelegramChat(t *testing.T) {
	a, provider := loginApp(t)
	var replies []string
	var removed []int64
	denyDelete := false
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			Chat int64  `json:"chat_id"`
			Text string `json:"text"`
			ID   int64  `json:"message_id"`
		}
		if e := json.NewDecoder(r.Body).Decode(&msg); e != nil {
			t.Error(e)
		}
		if msg.Chat != 100 {
			t.Error("sent to wrong chat")
		}
		switch r.URL.Path {
		case "/sendMessage":
			replies = append(replies, msg.Text)
			if strings.Contains(msg.Text, "test-") {
				t.Error("token echo")
			}
		case "/deleteMessage":
			removed = append(removed, msg.ID)
			if denyDelete {
				http.Error(w, "failed", 400)
				return
			}
		default:
			t.Error("unknown Telegram method")
		}
		fmt.Fprint(w, `{"ok":true,"result":true}`)
	}))
	defer tg.Close()
	b := &bot{a: a, client: tg.Client(), base: tg.URL}
	send := func(id int64, kind string, seq int64, body string) {
		t.Helper()
		if e := b.handle(context.Background(), update{Message: &message{Chat: chat{id, kind}, ID: seq, Text: body}}); e != nil {
			t.Fatal(e)
		}
	}
	send(100, "private", 1, "/start")
	if b.loginUntil.IsZero() || !strings.Contains(replies[0], "refresh-токен") {
		t.Fatal("no first-run prompt")
	}
	send(777, "private", 2, "test-candidate")
	send(100, "group", 3, "test-candidate")
	if len(replies) != 1 || len(removed) != 0 || !provider.needsToken.Load() {
		t.Fatal("accepted an unauthorized chat")
	}
	send(100, "private", 4, "/cancel")
	send(100, "private", 5, "test-candidate")
	if !provider.needsToken.Load() || len(removed) != 0 {
		t.Fatal("accepted a cancelled prompt")
	}
	send(100, "private", 6, "/login")
	send(100, "private", 7, "test-invalid")
	if !provider.needsToken.Load() || len(removed) != 1 || removed[0] != 7 {
		t.Fatal("invalid token handling")
	}
	send(100, "private", 8, "/login")
	denyDelete = true
	send(100, "private", 9, "test-candidate")
	if len(removed) != 2 || removed[1] != 9 || provider.needsToken.Load() || !b.loginUntil.IsZero() || !strings.Contains(replies[len(replies)-1], "вручную") {
		t.Fatal("missing confirmation or deletion failure notice")
	}
	send(100, "private", 10, "/login")
	b.loginUntil = time.Now().Add(-time.Minute)
	send(100, "private", 11, "test-replacement")
	if provider.c.refresh != "test-rotated" {
		t.Fatal("accepted expired prompt")
	}
}
