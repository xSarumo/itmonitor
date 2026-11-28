package itmonitor

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestSubscriptionModes(t *testing.T) {
	for _, tc := range []struct {
		name         string
		auto         bool
		canSign      bool
		allowedLater bool
		chosenName   string
		want         string
	}{
		{name: "notify only", canSign: true, want: found},
		{name: "auto booking", auto: true, canSign: true, chosenName: "Дартс", want: done},
		{name: "auto booking blocked", auto: true, want: found},
		{name: "auto booking resumes after alert", auto: true, allowedLater: true, chosenName: "Дартс", want: done},
		{name: "different sport in chosen", auto: true, canSign: true, chosenName: "Минифутбол", want: found},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			day := now.In(moscow).AddDate(0, 0, 1).Format("2006-01-02")
			requests := make(chan string, 10)
			var canSign atomic.Bool
			canSign.Store(tc.canSign)
			mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				requests <- r.Method + " " + r.URL.Path + " " + string(body)
				if r.Header.Get("Authorization") != "Bearer test" {
					t.Error("missing authorization")
				}
				switch r.URL.Path {
				case "/sign/schedule":
					if r.URL.Query().Has("sport_type_id") {
						t.Error("all-sports request has a sport filter")
					}
					fmt.Fprintf(w, `{"error_code":0,"result":[{"date":%q,"lessons":[{"id":135094,"section_name":"Дартс","time_slot_start":"08:10","available":1,"can_sign_in":{"can_sign_in":%t}}]}]}`, day, canSign.Load())
				case "/sign/schedule/lessons":
					if r.Header.Get("Content-Type") != "application/json" {
						t.Error("missing booking content type")
					}
					io.WriteString(w, `{"error_code":0,"result":[135094]}`)
				case "/sign/chosen":
					fmt.Fprintf(w, `{"error_code":0,"result":[{"lesson_groups":[]},{"section_name":%q,"lesson_groups":[{"lessons":[{"id":135094,"date_start":%q}]}]}]}`, tc.chosenName, day+"T08:10:00+03:00")
				default:
					http.NotFound(w, r)
				}
			}))
			defer mock.Close()
			provider := newLive(config{})
			provider.scheduleURL = mock.URL + "/sign/schedule"
			provider.access = "test"
			provider.expires = now.Add(time.Hour)
			s, err := openStore(filepath.Join(t.TempDir(), "watches.json"))
			if err != nil {
				t.Fatal(err)
			}
			a := &app{s: s, src: provider, checks: map[string]checkStatus{}}
			ctx := context.Background()
			act := action{Day: day, Sport: "all", LessonID: 135094, LessonName: "Минифутбол", LessonStart: "08:10", Auto: tc.auto}
			if err := a.subscribeMode(ctx, act); err == nil {
				t.Fatal("accepted a stale selection with the wrong sport")
			}
			act.LessonName = "Дартс"
			if err := a.subscribeMode(ctx, act); err != nil {
				t.Fatal(err)
			}
			a.tick(ctx, now)
			expected := []string{"GET /sign/schedule "}
			if tc.allowedLater {
				w := s.list()[0]
				if w.Phase != found || !w.Auto || w.BookingError != "" {
					t.Fatalf("expected an alert with auto booking still active, got %+v", w)
				}
				canSign.Store(true)
				clear(provider.cache)
				expected = append(expected, "GET /sign/schedule ")
			}
			a.tick(ctx, now)

			if tc.auto && canSign.Load() {
				expected = append(expected, "POST /sign/schedule/lessons [135094]", "GET /sign/chosen ")
			}
			if len(requests) != len(expected) {
				t.Fatalf("got %d requests, want %d", len(requests), len(expected))
			}
			for _, want := range expected {
				if got := <-requests; got != want {
					t.Fatalf("request = %q, want %q", got, want)
				}
			}
			w := s.list()[0]
			if w.Phase != tc.want {
				t.Fatalf("phase = %s, want %s", w.Phase, tc.want)
			}
			if tc.chosenName == "Минифутбол" && (w.BookingError == "" || w.autoPending()) {
				t.Fatal("unconfirmed booking must show an error and suppress automatic retry")
			}
		})
	}
}

func TestCancellationChecksChosen(t *testing.T) {
	for _, remains := range []bool{false, true} {
		t.Run(fmt.Sprint(remains), func(t *testing.T) {
			requests := make(chan string, 4)
			mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				requests <- r.Method + " " + r.URL.Path + " " + string(body)
				if r.Method == http.MethodDelete {
					io.WriteString(w, `{"error_code":0}`)
					return
				}
				id := 123
				if remains {
					id = 456
				}
				fmt.Fprintf(w, `{"error_code":0,"result":[{"lesson_groups":[{"lessons":[{"id":%d}]}]}]}`, id)
			}))
			defer mock.Close()
			provider := newLive(config{})
			provider.scheduleURL = mock.URL + "/sign/schedule"
			provider.access = "test"
			provider.expires = time.Now().Add(time.Hour)

			err := provider.booking(context.Background(), Lesson{ID: 456}, true)
			if (err != nil) != remains {
				t.Fatalf("cancellation error = %v, lesson remains = %v", err, remains)
			}
			if len(requests) != 2 {
				t.Fatalf("got %d requests, want 2", len(requests))
			}
			if got := <-requests; got != "DELETE /sign/schedule/lessons [456]" {
				t.Fatal(got)
			}
			if got := <-requests; got != "GET /sign/chosen " {
				t.Fatal(got)
			}
		})
	}
}
