package itmonitor

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"

	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func sendJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, e error) {
	sendJSON(w, status, map[string]string{"error": e.Error()})
}

type action struct {
	Auto         bool   `json:"auto"`
	Sport        string `json:"sport"`
	RefreshToken string `json:"refreshToken"`
	Device       string `json:"device"`
	Token        string `json:"token"`
	Day          string `json:"day"`
	LessonID     int    `json:"lessonId"`
	LessonName   string `json:"lessonName"`
	LessonStart  string `json:"lessonStart"`
	ID           string `json:"id"`
	Cycle        int    `json:"cycle"`
	Yes          *bool  `json:"yes"`
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/widget", func(w http.ResponseWriter, r *http.Request) { sendJSON(w, 200, a.widget()) })
	mux.HandleFunc("GET /api/widget-access", func(w http.ResponseWriter, r *http.Request) {
		sendJSON(w, 200, map[string]string{"token": a.widgetToken()})
	})
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		account, liveMode := a.src.(*live)
		sendJSON(w, 200, map[string]any{"pushAvailable": a.push != nil, "needsToken": liveMode && account.needsToken.Load(), "watches": a.s.list(), "checks": a.status(), "building": a.c.buildingName, "demo": a.c.demo, "telegram": a.c.botToken != "" && a.c.chat != 0, "today": time.Now().In(moscow).Format("2006-01-02")})
	})
	mux.HandleFunc("GET /api/sports", func(w http.ResponseWriter, r *http.Request) {
		account, ok := a.src.(*live)
		if !ok {
			sendJSON(w, 200, []sportType{})
			return
		}
		types, err := account.sports(r.Context())
		if err != nil {
			fail(w, 502, err)
			return
		}
		sendJSON(w, 200, types)
	})
	mux.HandleFunc("GET /api/lessons", func(w http.ResponseWriter, r *http.Request) {
		day := r.URL.Query().Get("day")
		if !validDay(day, time.Now()) {
			fail(w, 400, errors.New("недопустимая дата"))
			return
		}
		rows, e := a.filteredLessons(r.Context(), day, r.URL.Query().Get("sport"))
		if e != nil {
			fail(w, 502, e)
			return
		}
		sendJSON(w, 200, rows)
	})
	mux.HandleFunc("POST /api/{op}", func(w http.ResponseWriter, r *http.Request) {
		var act action
		typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if typ != "application/json" {
			fail(w, 415, errors.New("ожидается JSON"))
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, e := url.Parse(origin)
			if e != nil || !strings.EqualFold(u.Host, r.Host) {
				fail(w, 403, errors.New("недопустимый источник"))
				return
			}
		}
		limit := int64(4096)
		if r.PathValue("op") == "login" {
			limit = 64 << 10
		}
		if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(&act); e != nil {
			fail(w, 400, errors.New("некорректный запрос"))
			return
		}
		var e error
		switch r.PathValue("op") {
		case "push-register", "push-remove":
			if a.push == nil {
				fail(w, 503, errors.New("серверу нужна настройка Firebase"))
				return
			}
			e = a.push.register(act.Device, act.Token, r.PathValue("op") == "push-remove")
		case "login":
			account, ok := a.src.(*live)
			if !ok {
				fail(w, 409, errors.New("включите рабочий режим в .env"))
				return
			}
			if e := account.connect(r.Context(), act.RefreshToken); e != nil {
				status := http.StatusBadGateway
				if errors.Is(e, errInvalidToken) || errors.Is(e, errRejectedToken) {
					status = http.StatusUnprocessableEntity
				}
				if errors.Is(e, errSaveToken) {
					status = http.StatusInternalServerError
				}
				fail(w, status, e)
				return
			}
		case "subscribe":
			e = a.subscribeMode(r.Context(), act)
		case "cancel-booking":
			e = a.cancelBooking(r.Context(), act)
		case "remove":
			a.bookingMu.Lock()
			e = a.s.remove(act.ID)
			a.bookingMu.Unlock()
		case "answer":
			if act.Yes == nil {
				e = errors.New("выберите ответ")
			} else {
				e = a.s.answer(act.ID, act.Cycle, *act.Yes)
			}
		case "demo-open":
			d, ok := a.src.(*demoSource)
			if !ok {
				http.NotFound(w, r)
				return
			}
			foundWatch := false
			for _, sub := range a.s.list() {
				if sub.ID == act.ID && sub.Phase == watching {
					d.open(sub.Lesson.Day, sub.Lesson.ID)
					foundWatch = true
					break
				}
			}
			if !foundWatch {
				e = errStale
			}
		default:
			http.NotFound(w, r)
			return
		}
		if e != nil {
			fail(w, 409, e)
			return
		}
		sendJSON(w, 200, map[string]bool{"ok": true})
	})
	if a.assets != nil {
		mux.Handle("GET /", http.FileServer(http.FS(a.assets)))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
		widgetAccess := r.Method == "GET" && r.URL.Path == "/api/widget" && a.c.password != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+a.widgetToken())) == 1
		if a.c.password != "" && !widgetAccess {
			user, pwd, ok := r.BasicAuth()
			h := sha256.Sum256([]byte(pwd))
			want := sha256.Sum256([]byte(a.c.password))
			if !ok || user != "sport" || subtle.ConstantTimeCompare(h[:], want[:]) != 1 {
				w.Header().Set("WWW-Authenticate", `Basic realm="ITMO Sport", charset="UTF-8"`)
				http.Error(w, "Требуется вход", 401)
				return
			}
		} else if !widgetAccess {
			host := r.Host
			if h, _, e := net.SplitHostPort(host); e == nil {
				host = h
			}
			if host != "localhost" && !net.ParseIP(host).IsLoopback() {
				http.Error(w, "Разрешён только локальный доступ", 403)
				return
			}
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		mux.ServeHTTP(w, r)
	})
}
func Run(assets fs.FS) {
	c, e := loadConfig(".env")
	if e != nil {
		log.Fatal(e)
	}
	mode := "live"
	if c.demo {
		mode = "demo"
	}
	s, e := openStore(filepath.Join(c.dataDir, mode+"-watches.json"))
	if e != nil {
		log.Fatal(e)
	}
	a := &app{c: c, s: s, assets: assets, checks: map[string]checkStatus{}}
	if c.demo {
		a.src = &demoSource{opened: map[string]bool{}}
	} else {
		a.src = newLive(c)
	}
	if c.firebase != "" {
		a.push, e = openPush(c, mode)
		if e != nil {
			log.Fatal(e)
		}
	}
	listener, e := net.Listen("tcp", c.addr)
	if e != nil {
		log.Fatal(e)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{Handler: a.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 40 * time.Second, IdleTimeout: 60 * time.Second}
	go a.monitor(ctx)
	if a.push != nil {
		go a.push.run(ctx, a)
	}
	if c.botToken != "" {
		b := &bot{a: a, client: &http.Client{Timeout: 35 * time.Second}, base: "https://api.telegram.org/bot" + c.botToken}
		go b.poll(ctx)
		if c.chat != 0 {
			go b.notify(ctx)
		}
	}
	go func() {
		<-ctx.Done()
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(closeCtx)
	}()
	log.Printf("itmonitor · http://%s · %s", listener.Addr(), mode)
	if e = srv.Serve(listener); e != nil && !errors.Is(e, http.ErrServerClosed) {
		log.Fatal(e)
	}
}

func (a *app) cancelBooking(ctx context.Context, act action) error {
	account, ok := a.src.(*live)
	if !ok {
		return errors.New("отмена записи доступна в рабочем режиме")
	}
	a.bookingMu.Lock()
	defer a.bookingMu.Unlock()
	rows, err := a.filteredLessons(ctx, act.Day, act.Sport)
	if err != nil {
		return err
	}
	for _, l := range rows {
		if l.ID != act.LessonID || !l.Signed || !l.Begins.After(time.Now()) {
			continue
		}
		for _, w := range a.s.list() {
			if w.autoPending() && w.Lesson.ID == l.ID && w.Lesson.Day == l.Day {
				if err := a.transition(w, done, time.Now(), nil); err != nil {
					return err
				}
			}
		}
		return account.booking(ctx, l, true)
	}
	return errors.New("активная запись не найдена")
}
