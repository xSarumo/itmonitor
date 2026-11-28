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
	"sync"
	"testing"
	"time"
)

func demoApp(t *testing.T) *app {
	t.Helper()
	s, e := openStore(filepath.Join(t.TempDir(), "data", "state.json"))
	if e != nil {
		t.Fatal(e)
	}
	return &app{c: config{demo: true, chat: 100, buildingName: "Вяземский переулок"}, s: s, src: &demoSource{opened: map[string]bool{}}, checks: map[string]checkStatus{}}
}
func post(t *testing.T, a *app, op, body string, expected int) {
	t.Helper()
	req := httptest.NewRequest("POST", "http://localhost/api/"+op, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, req)
	if w.Code != expected {
		t.Fatalf("%s: HTTP %d: %s", op, w.Code, w.Body.String())
	}
}
func TestWebAndTelegramLifecycle(t *testing.T) {
	a := demoApp(t)
	ctx := context.Background()
	now := time.Now()
	day := now.In(moscow).AddDate(0, 0, 1).Format("2006-01-02")
	subscribe := fmt.Sprintf(`{"day":%q,"lessonId":1}`, day)
	var mu sync.Mutex
	var messages []string
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sendMessage" {
			var msg struct {
				Text string `json:"text"`
				Keys struct {
					Rows [][]button `json:"inline_keyboard"`
				} `json:"reply_markup"`
			}
			if e := json.NewDecoder(r.Body).Decode(&msg); e != nil {
				t.Error(e)
			}
			mu.Lock()
			messages = append(messages, msg.Text)
			mu.Unlock()
			if strings.Contains(msg.Text, "Успел записаться") && len(msg.Keys.Rows[0]) != 2 {
				t.Error("нет обоих вариантов ответа")
			}
		}
		fmt.Fprint(w, `{"ok":true,"result":true}`)
	}))
	defer tg.Close()
	b := &bot{a: a, base: tg.URL, client: tg.Client()}
	sendUpdate := func(chatID int64, cmd string) {
		t.Helper()
		u := update{Message: &message{Chat: chat{chatID, "private"}, Text: cmd}}
		if e := b.handle(ctx, u); e != nil {
			t.Fatal(e)
		}
	}
	sendUpdate(999, "sub "+day+" 1")
	if len(a.s.list()) != 0 {
		t.Fatal("доступ постороннего")
	}
	sendUpdate(100, "sub "+day+" 1")
	post(t, a, "subscribe", subscribe, 200)
	if len(a.s.list()) != 1 {
		t.Fatal("дубликат подписки")
	}
	watch := func() Watch { return a.s.list()[0] }
	expect := func(want string) {
		t.Helper()
		if got := watch().Phase; got != want {
			t.Fatalf("%s != %s", got, want)
		}
	}
	a.tick(ctx, now)
	expect(watching)
	post(t, a, "demo-open", fmt.Sprintf(`{"id":%q}`, watch().ID), 200)
	a.tick(ctx, now.Add(3*time.Second))
	expect(found)
	if e := b.deliver(ctx, now); e != nil {
		t.Fatal(e)
	}
	opened := watch()
	if opened.AlertSent.IsZero() {
		t.Fatal("уведомление не отправлено")
	}
	a.tick(ctx, opened.FoundAt.Add(89*time.Second))
	expect(found)
	a.tick(ctx, opened.FoundAt.Add(90*time.Second))
	expect(asking)
	if e := b.deliver(ctx, opened.AlertSent.Add(90*time.Second)); e != nil {
		t.Fatal(e)
	}
	if e := b.deliver(ctx, opened.AlertSent.Add(91*time.Second)); e != nil {
		t.Fatal(e)
	}
	mu.Lock()
	got := strings.Join(messages, "\n")
	mu.Unlock()
	if strings.Count(got, "Появилось место!") != 1 || strings.Count(got, "Успел записаться?") != 1 {
		t.Fatal(got)
	}
	s, e := openStore(a.s.path)
	if e != nil {
		t.Fatal(e)
	}
	a.s = s
	expect(asking)
	// Telegram callback and web button target the same stored subscription.
	var cb update
	raw := fmt.Sprintf(`{"callback_query":{"id":"q","from":{"id":100},"message":{"chat":{"id":100,"type":"private"}},"data":"no %s 1"}}`, watch().ID)
	if e = json.Unmarshal([]byte(raw), &cb); e != nil {
		t.Fatal(e)
	}
	if e = b.handle(ctx, cb); e != nil {
		t.Fatal(e)
	}
	expect(watching)
	a.tick(ctx, now.Add(2*time.Minute))
	expect(found)
	a.tick(ctx, now.Add(4*time.Minute))
	expect(asking)
	post(t, a, "answer", fmt.Sprintf(`{"id":%q,"cycle":1,"yes":true}`, watch().ID), 409)
	post(t, a, "answer", fmt.Sprintf(`{"id":%q,"cycle":2,"yes":true}`, watch().ID), 200)
	expect(done)
	a.tick(ctx, now.Add(5*time.Minute))
	expect(done)
	post(t, a, "remove", fmt.Sprintf(`{"id":%q}`, watch().ID), 200)
	if len(a.s.list()) != 0 {
		t.Fatal("подписка не удалена")
	}
}
func TestOAuthRotationAndSchedule(t *testing.T) {
	day := "2026-11-28"
	path := filepath.Join(t.TempDir(), ".env")
	if e := os.WriteFile(path, []byte("REFRESH_TOKEN=old\nDEMO_MODE=false\n"), 0600); e != nil {
		t.Fatal(e)
	}
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			calls++
			want := "old"
			if calls == 2 {
				want = "new"
			}
			if r.FormValue("refresh_token") != want || r.FormValue("grant_type") != "refresh_token" || r.FormValue("client_id") != "student-personal-cabinet" {
				t.Error("неверный обмен токена")
			}
			fmt.Fprintf(w, `{"access_token":"access%d","refresh_token":"new","expires_in":300}`, calls)
		case "/schedule":
			if r.Header.Get("Authorization") == "Bearer access1" {
				w.WriteHeader(401)
				return
			}
			if r.Header.Get("Authorization") != "Bearer access2" || r.URL.Query().Get("date_end") != "2026-11-29" || r.URL.Query().Get("building_id") != "5" || r.URL.Query().Get("sport_type_id") != "36" {
				t.Error("неверный запрос расписания")
			}
			fmt.Fprintf(w, `[{"date":"2026-11-28","lessons":[{"id":13,"section_name":"Спорт","time_slot_start":"09:00:00","time_slot_end":"10:30","available":1,"can_sign_in":{"can_sign_in":false,"unavailable_reasons":["ограничение"]}}]},{"date":"2026-11-29","lessons":[]}]`)
		default:
			t.Error("неизвестный запрос")
		}
	}))
	defer srv.Close()
	a := newLive(config{refresh: "old", envPath: path, sport: "36", building: "5"})
	a.tokenURL = srv.URL + "/token"
	a.scheduleURL = srv.URL + "/schedule"
	rows, e := a.schedule(context.Background(), day)
	if e != nil || len(rows) != 1 {
		t.Fatal(rows, e)
	}
	l := rows[0]
	if l.Start != "09:00" || l.Available != 1 || l.CanSign || len(l.Reasons) != 1 {
		t.Fatal(l)
	}
	raw, e := os.ReadFile(path)
	if e != nil || string(raw) != "REFRESH_TOKEN=new\nDEMO_MODE=false\n" || calls != 2 {
		t.Fatal("ротация или сохранение токена")
	}
}
func TestRejectedWriteAndExpiry(t *testing.T) {
	a := demoApp(t)
	r := httptest.NewRequest("POST", "http://localhost/api/remove", strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "https://example.org")
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	a.c.password = "long-demo-password"
	w = httptest.NewRecorder()
	a.routes().ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/state", nil))
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	l := Lesson{ID: 1, Begins: time.Now().Add(-time.Minute)}
	if e := a.s.add(l); e != nil {
		t.Fatal(e)
	}
	a.tick(context.Background(), time.Now())
	if a.s.list()[0].Phase != expired {
		t.Fatal("не завершилась просроченная подписка")
	}
}

func TestScheduleBackoffAndDayObject(t *testing.T) {
	const day = "2026-11-28"
	examples := []string{`{"date":"2026-11-28","lessons":[]}`, `[]`}
	for _, raw := range examples {
		rows, e := decodeSchedule([]byte(raw), day)
		if e != nil || len(rows) != 0 {
			t.Fatalf("empty schedule: %v", e)
		}
	}
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Header().Set("Retry-After", "20")
		w.WriteHeader(429)
	}))
	defer srv.Close()
	a := newLive(config{})
	a.access = "valid"
	a.expires = time.Now().Add(time.Hour)
	a.scheduleURL = srv.URL
	for _, d := range []string{day, "2026-11-29"} {
		if _, e := a.schedule(context.Background(), d); e == nil {
			t.Fatal("expected backoff")
		}
	}
	if n != 1 || time.Until(a.backoff) < 18*time.Second {
		t.Fatal("Retry-After ignored")
	}
}

func TestRetryTelegramDelivery(t *testing.T) {
	a := demoApp(t)
	ctx := context.Background()
	now := time.Now()
	day := now.In(moscow).AddDate(0, 0, 1).Format("2006-01-02")
	if e := a.subscribe(ctx, day, 2); e != nil {
		t.Fatal(e)
	}
	a.tick(ctx, now)
	sends := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sends++
		if sends == 1 {
			http.Error(w, "temporary failure", 500)
			return
		}
		fmt.Fprint(w, `{"ok":true,"result":true}`)
	}))
	defer srv.Close()
	b := &bot{a: a, base: srv.URL, client: srv.Client()}
	if b.deliver(ctx, now) == nil || !a.s.list()[0].AlertSent.IsZero() {
		t.Fatal("failure recorded as a delivery")
	}
	a.tick(ctx, now.Add(2*time.Minute))
	if e := b.deliver(ctx, now); e != nil {
		t.Fatal(e)
	}
	w := a.s.list()[0]
	if e := b.deliver(ctx, w.AlertSent.Add(89*time.Second)); e != nil {
		t.Fatal(e)
	}
	if sends != 2 {
		t.Fatal("question arrived too soon")
	}
	if e := b.deliver(ctx, w.AlertSent.Add(90*time.Second)); e != nil {
		t.Fatal(e)
	}
	if sends != 3 || !a.s.list()[0].QuestionSent {
		t.Fatal("question missing")
	}
}
