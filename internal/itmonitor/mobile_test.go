package itmonitor

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestMobileSportFilter(t *testing.T) {
	dir := t.TempDir()
	day := time.Now().In(moscow).AddDate(0, 0, 1).Format("2006-01-02")
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sport_types":
			io.WriteString(w, `{"error_code":0,"result":[{"id":5,"value":"Дартс"}]}`)
		case "/sign/schedule":
			if r.URL.Query().Get("sport_type_id") != "5" || r.URL.Query().Get("date_start") != day {
				t.Errorf("unexpected schedule query: %s", r.URL.RawQuery)
			}
			fmt.Fprintf(w, `[{"date":%q,"lessons":[{"id":42,"section_name":"Дартс","time_slot_start":"08:10"}]}]`, day)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()
	a, err := phoneApp(dir)
	if err != nil {
		t.Fatal(err)
	}
	account := a.src.(*live)
	account.scheduleURL = mock.URL + "/sign/schedule"
	account.access = "test"
	account.expires = time.Now().Add(time.Hour)

	in := MobileRequest{Mode: "phone", Directory: dir, Op: "sports"}
	raw, err := MobileCall(in)
	var sports []sportType
	if err != nil || json.Unmarshal(raw, &sports) != nil || len(sports) != 1 || sports[0].ID != 5 {
		t.Fatalf("mobile sports: %s, %v", raw, err)
	}
	in.Op, in.Day, in.Sport = "lessons", day, "5"
	raw, err = MobileCall(in)
	var lessons []Lesson
	if err != nil || json.Unmarshal(raw, &lessons) != nil || len(lessons) != 1 || lessons[0].SportFilter != "5" {
		t.Fatalf("filtered mobile schedule: %s, %v", raw, err)
	}
}
