package itmonitor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPushFromBackgroundAndWidgetScope(t *testing.T) {
	a := demoApp(t)
	a.c.password = "test-mobile-password"
	ctx := context.Background()
	now := time.Now()
	day := now.In(moscow).AddDate(0, 0, 1).Format("2006-01-02")
	const id = "aabbccddeeff00112233445566778899"
	var events []string
	fcm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Message struct {
				Token        string
				Data         map[string]string
				Notification map[string]string
			}
		}
		if json.NewDecoder(req.Body).Decode(&body) != nil || body.Message.Token != "test-fcm" || body.Message.Data["id"] == "" || body.Message.Notification["title"] == "" {
			t.Error("invalid push payload")
		}
		events = append(events, body.Message.Data["phase"])
		w.WriteHeader(200)
	}))
	defer fcm.Close()
	p := &pushStore{devices: map[string]pushDevice{}, path: filepath.Join(t.TempDir(), "push.json"), endpoint: fcm.URL, client: fcm.Client()}
	if e := p.register(id, "test-fcm", false); e != nil {
		t.Fatal(e)
	}
	a.push = p
	if e := a.subscribe(ctx, day, 2); e != nil {
		t.Fatal(e)
	}
	a.tick(ctx, time.Now())
	if e := p.deliver(ctx, a); e != nil {
		t.Fatal(e)
	}
	if e := p.deliver(ctx, a); e != nil {
		t.Fatal(e)
	}
	if len(events) != 1 || events[0] != found {
		t.Fatalf("%v", events)
	}
	a.tick(ctx, time.Now().Add(91*time.Second))
	if e := p.deliver(ctx, a); e != nil {
		t.Fatal(e)
	}
	if len(events) != 1 {
		t.Fatal("question sent early")
	}
	for k := range p.devices[id].Delivered {
		p.devices[id].Delivered[k] = time.Now().Add(-91 * time.Second)
	}
	if e := p.deliver(ctx, a); e != nil {
		t.Fatal(e)
	}
	if e := p.deliver(ctx, a); e != nil {
		t.Fatal(e)
	}
	if len(events) != 2 || events[1] != asking {
		t.Fatalf("%v", events)
	}
	w := a.s.list()[0]
	if e := a.s.answer(w.ID, w.Cycle, false); e != nil {
		t.Fatal(e)
	}
	a.tick(ctx, time.Now())
	if e := p.deliver(ctx, a); e != nil {
		t.Fatal(e)
	}
	if len(events) != 3 || events[2] != found {
		t.Fatalf("no resumed cycle: %v", events)
	}
	for path, want := range map[string]int{"/api/widget": 200, "/api/state": 401, "/api/widget-access": 401} {
		req := httptest.NewRequest("GET", "https://localhost"+path, nil)
		req.Header.Set("Authorization", "Bearer "+a.widgetToken())
		res := httptest.NewRecorder()
		a.routes().ServeHTTP(res, req)
		if res.Code != want || strings.Contains(res.Body.String(), a.c.password) || strings.Contains(res.Body.String(), "test-fcm") {
			t.Fatalf("%s: %d", path, res.Code)
		}
	}
}

func TestMobileDemoContract(t *testing.T) {
	in := MobileRequest{Directory: t.TempDir(), Op: "state"}
	raw, e := MobileCall(in)
	if e != nil || !strings.Contains(string(raw), `"demo":true`) {
		t.Fatal(string(raw), e)
	}
	in.Origin = "http://example.test"
	if _, e = MobileCall(in); e == nil {
		t.Fatal("accepted unencrypted API endpoint")
	}
}
