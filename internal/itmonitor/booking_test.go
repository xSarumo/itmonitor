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
		signed       bool
		canSign      bool
		allowedLater bool
		chosenName   string
		want         string
	}{
		{name: "notify only", canSign: true, want: found},
		{name: "notify for signed lesson", signed: true, want: found},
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
					fmt.Fprintf(w, `{"error_code":0,"result":[{"date":%q,"lessons":[{"id":135094,"section_name":"Дартс","time_slot_start":"08:10","signed":%t,"available":1,"can_sign_in":{"can_sign_in":%t}}]}]}`, day, tc.signed, canSign.Load())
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
			if tc.signed {
				act.Auto = true
				if err := a.subscribeMode(ctx, act); err == nil {
					t.Fatal("enabled automatic booking for a signed lesson")
				}
				act.Auto = false
			}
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

func TestAutoBookingRetriesHTTP400(t *testing.T) {
	for _, tc := range []struct {
		name        string
		postStatus  int
		successOn   int
		seatsAfter  int
		signedAfter bool
		wantPosts   int
		wantPhase   string
	}{
		{name: "fourth attempt succeeds", postStatus: 400, successOn: 4, seatsAfter: 1, wantPosts: 4, wantPhase: done},
		{name: "stops after three retries", postStatus: 400, seatsAfter: 1, wantPosts: 4, wantPhase: found},
		{name: "seat disappears", postStatus: 400, wantPosts: 1, wantPhase: watching},
		{name: "already signed on refresh", postStatus: 400, signedAfter: true, wantPosts: 1, wantPhase: done},
		{name: "other HTTP error", postStatus: 500, seatsAfter: 1, wantPosts: 1, wantPhase: found},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			day := now.In(moscow).AddDate(0, 0, 1).Format("2006-01-02")
			type request struct {
				method string
				at     time.Time
			}
			requests := make(chan request, 20)
			var posts atomic.Int32
			mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests <- request{r.Method + " " + r.URL.Path, time.Now()}
				switch r.URL.Path {
				case "/sign/schedule":
					if r.URL.Query().Get("sport_type_id") != "5" {
						t.Error("schedule request lost the sport filter")
					}
					seats, signed := 1, false
					if posts.Load() > 0 {
						seats, signed = tc.seatsAfter, tc.signedAfter
					}
					fmt.Fprintf(w, `[{"date":%q,"lessons":[{"id":42,"section_name":"Дартс","time_slot_start":"08:10","available":%d,"signed":%t,"can_sign_in":{"can_sign_in":true}}]}]`, day, seats, signed)
				case "/sign/schedule/lessons":
					if int(posts.Add(1)) == tc.successOn {
						io.WriteString(w, `{"error_code":0}`)
					} else {
						w.WriteHeader(tc.postStatus)
					}
				case "/sign/chosen":
					fmt.Fprintf(w, `[{"section_name":"Дартс","lesson_groups":[{"lessons":[{"id":42,"date_start":%q}]}]}]`, day+"T08:10:00+03:00")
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
			if err := a.subscribeMode(ctx, action{Day: day, Sport: "5", LessonID: 42, Auto: true}); err != nil {
				t.Fatal(err)
			}
			a.tick(ctx, now)
			if got := int(posts.Load()); got != tc.wantPosts {
				t.Fatalf("got %d booking requests, want %d", got, tc.wantPosts)
			}
			if watch := s.list()[0]; watch.Phase != tc.wantPhase || (watch.BookingError != "") != (tc.wantPhase == found) {
				t.Fatalf("unexpected subscription after booking: %+v", watch)
			}
			want := []string{"GET /sign/schedule", "POST /sign/schedule/lessons"}
			for i := 1; i < tc.wantPosts; i++ {
				want = append(want, "GET /sign/schedule", "POST /sign/schedule/lessons")
			}
			if tc.wantPhase == watching || tc.signedAfter {
				want = append(want, "GET /sign/schedule")
			}
			if tc.successOn > 0 {
				want = append(want, "GET /sign/chosen")
			}
			if len(requests) != len(want) {
				t.Fatalf("got %d requests, want %d", len(requests), len(want))
			}
			var previous request
			for _, method := range want {
				got := <-requests
				if got.method != method {
					t.Fatalf("request = %q, want %q", got.method, method)
				}
				if got.method == "GET /sign/schedule" && previous.method == "POST /sign/schedule/lessons" &&
					got.at.Sub(previous.at) < 500*time.Millisecond {
					t.Fatal("schedule was rechecked before the retry delay")
				}
				previous = got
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
