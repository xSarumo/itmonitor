package itmonitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Lesson struct {
	Signed      bool      `json:"signed"`
	SportFilter string    `json:"sportFilter,omitempty"`
	ID          int       `json:"id"`
	Name        string    `json:"name"`
	Room        string    `json:"room"`
	Day         string    `json:"day"`
	Start       string    `json:"start"`
	End         string    `json:"end"`
	Begins      time.Time `json:"begins"`
	Available   int       `json:"available"`
	Limit       int       `json:"limit"`
	CanSign     bool      `json:"canSign"`
	Reasons     []string  `json:"reasons,omitempty"`
}
type source interface {
	schedule(context.Context, string) ([]Lesson, error)
}
type cachedDay struct {
	lessons []Lesson
	err     error
	until   time.Time
}
type live struct {
	needsToken                                    atomic.Bool
	mu                                            sync.Mutex
	c                                             config
	client                                        *http.Client
	tokenURL, scheduleURL, access, pendingRefresh string
	expires, backoff                              time.Time
	cache                                         map[string]cachedDay
}

func newLive(c config) *live {
	a := &live{c: c, client: &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}, tokenURL: "https://id.itmo.ru/auth/realms/itmo/protocol/openid-connect/token", scheduleURL: "https://my.itmo.ru/api/sport/sign/schedule", cache: map[string]cachedDay{}}
	a.needsToken.Store(c.refresh == "")
	return a
}
func (a *live) request(ctx context.Context, method, endpoint, body string) ([]byte, int, error) {
	req, e := http.NewRequestWithContext(ctx, method, endpoint, strings.NewReader(body))
	if e != nil {
		return nil, 0, e
	}
	if endpoint == a.tokenURL {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req.Header.Set("Authorization", "Bearer "+a.access)
		if method != http.MethodGet {
			req.Header.Set("Content-Type", "application/json")
		}
	}
	r, e := a.client.Do(req)
	if e != nil {
		return nil, 0, errors.New("ИТМО не отвечает")
	}
	defer r.Body.Close()
	if r.StatusCode == 429 || r.StatusCode == 503 {
		wait := 15 * time.Second
		v := r.Header.Get("Retry-After")
		if sec, e := strconv.Atoi(v); e == nil && sec > 0 {
			wait = time.Duration(sec) * time.Second
		} else if d, e := http.ParseTime(v); e == nil && time.Until(d) > 0 {
			wait = time.Until(d)
		}
		a.backoff = time.Now().Add(wait)
	}
	if r.StatusCode != 200 {
		return nil, r.StatusCode, fmt.Errorf("ИТМО вернул HTTP %d", r.StatusCode)
	}
	const max = 8 << 20
	b, e := io.ReadAll(io.LimitReader(r.Body, max+1))
	if len(b) > max {
		return nil, 200, errors.New("расписание слишком большое")
	}
	return b, 200, e
}

var errNeedsToken = errors.New("для подключения ИТМО введите refresh-токен")
var errRejectedToken = errors.New("ИТМО отклонил refresh-токен. Проверьте его или введите новый")
var errInvalidToken = errors.New("введите refresh-токен одной строкой")
var errSaveToken = errors.New("не удалось сохранить refresh-токен в .env")

type tokenPair struct {
	Access   string `json:"access_token"`
	Refresh  string `json:"refresh_token"`
	Lifetime int    `json:"expires_in"`
}

func validToken(raw string) bool {
	if len(raw) == 0 || len(raw) > 32768 {
		return false
	}
	for _, r := range raw {
		if r < 33 || r > 126 {
			return false
		}
	}
	return true
}

// Callers serialize exchanges because ITMO can rotate the refresh token.
func (a *live) exchange(ctx context.Context, raw string) (tokenPair, error) {
	var t tokenPair
	form := url.Values{"grant_type": {"refresh_token"}, "client_id": {"student-personal-cabinet"}, "refresh_token": {raw}, "scopes": {"openid profile"}}
	b, status, e := a.request(ctx, "POST", a.tokenURL, form.Encode())
	if status == 400 || status == 401 {
		return t, errRejectedToken
	}
	if e != nil {
		return t, e
	}
	if json.Unmarshal(b, &t) != nil || t.Access == "" {
		return t, errors.New("ИТМО не выдал access-токен")
	}
	if t.Refresh == "" {
		t.Refresh = raw
	}
	if !validToken(t.Refresh) {
		return t, errors.New("ИТМО вернул некорректный refresh-токен")
	}
	return t, nil
}
func (a *live) useTokens(t tokenPair) {
	a.c.refresh = t.Refresh
	a.access = t.Access
	a.expires = time.Now().Add(time.Duration(t.Lifetime) * time.Second)
	a.needsToken.Store(false)
}
func (a *live) connect(ctx context.Context, token string) error {
	token = strings.TrimSpace(token)
	if !validToken(token) {
		return errInvalidToken
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if time.Now().Before(a.backoff) {
		return errors.New("ИТМО временно ограничил запросы")
	}
	t, e := a.exchange(ctx, token)
	if e != nil {
		return e
	}
	if e = saveRefresh(a.c.envPath, t.Refresh); e != nil {
		// The provider may have invalidated the current credential during this exchange.
		if token == a.c.refresh {
			a.useTokens(t)
			a.pendingRefresh = t.Refresh
		}
		return errSaveToken
	}
	a.useTokens(t)
	a.pendingRefresh = ""
	clear(a.cache)
	return nil
}
func (a *live) credentials(ctx context.Context) error {
	if a.pendingRefresh != "" {
		if saveRefresh(a.c.envPath, a.pendingRefresh) != nil {
			return errSaveToken
		}
		a.pendingRefresh = ""
	}
	if a.access != "" && time.Now().Add(10*time.Second).Before(a.expires) {
		return nil
	}
	if a.needsToken.Load() {
		return errNeedsToken
	}
	t, e := a.exchange(ctx, a.c.refresh)
	if e != nil {
		if errors.Is(e, errRejectedToken) {
			a.needsToken.Store(true)
		}
		return e
	}
	rotated := t.Refresh != a.c.refresh
	a.useTokens(t)
	if rotated {
		if saveRefresh(a.c.envPath, t.Refresh) != nil {
			a.pendingRefresh = t.Refresh
			return errSaveToken
		}
	}
	return nil
}
func (a *live) schedule(ctx context.Context, day string) ([]Lesson, error) {
	return a.filtered(ctx, day, a.c.sport)
}
func (a *live) filtered(ctx context.Context, day, sport string) ([]Lesson, error) {
	return a.loadSchedule(ctx, day, sport, false)
}
func (a *live) loadSchedule(ctx context.Context, day, sport string, fresh bool) ([]Lesson, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := day + "/" + sport
	now := time.Now()
	if c, ok := a.cache[key]; !fresh && ok && c.until.After(now) {
		return c.lessons, c.err
	}
	if now.Before(a.backoff) {
		return nil, errors.New("ИТМО временно ограничил запросы")
	}
	rows, e := a.fetch(ctx, day, sport)
	for k, c := range a.cache {
		if !c.until.After(now) {
			delete(a.cache, k)
		}
	}
	a.cache[key] = cachedDay{rows, e, now.Add(2 * time.Second)}
	return rows, e
}
func (a *live) fetch(ctx context.Context, day, sport string) ([]Lesson, error) {
	d, e := time.Parse("2006-01-02", day)
	if e != nil {
		return nil, e
	}
	q := url.Values{"building_id": {a.c.building}, "date_start": {day}, "date_end": {d.AddDate(0, 0, 1).Format("2006-01-02")}}
	if sport != "all" && sport != "" {
		q.Set("sport_type_id", sport)
	}
	var b []byte
	for i := 0; i < 2; i++ {
		if e = a.credentials(ctx); e != nil {
			return nil, e
		}
		var code int
		b, code, e = a.request(ctx, "GET", a.scheduleURL+"?"+q.Encode(), "")
		if code == 401 && i == 0 {
			a.access = ""
			continue
		}
		break
	}
	if e != nil {
		return nil, e
	}
	rows, err := decodeSchedule(b, day)
	for i := range rows {
		rows[i].SportFilter = sport
	}
	return rows, err
}

type apiDay struct {
	Date    string `json:"date"`
	Lessons []struct {
		Signed    bool   `json:"signed"`
		ID        int    `json:"id"`
		Name      string `json:"section_name"`
		Room      string `json:"room_name"`
		Start     string `json:"time_slot_start"`
		End       string `json:"time_slot_end"`
		Date      string `json:"date"`
		DateEnd   string `json:"date_end"`
		Available int    `json:"available"`
		Limit     int    `json:"limit"`
		Can       struct {
			Yes     bool     `json:"can_sign_in"`
			Reasons []string `json:"unavailable_reasons"`
		} `json:"can_sign_in"`
	} `json:"lessons"`
}

func clock(slot, stamp string) string {
	for _, layout := range []string{"15:04:05", "15:04"} {
		if t, e := time.Parse(layout, slot); e == nil {
			return t.Format("15:04")
		}
	}
	if t, e := time.Parse(time.RFC3339, stamp); e == nil {
		return t.In(moscow).Format("15:04")
	}
	return ""
}
func decodeSchedule(b []byte, day string) ([]Lesson, error) {
	b, err := unwrap(b)
	if err != nil {
		return nil, err
	}
	var days []apiDay
	s := strings.TrimSpace(string(b))
	if strings.HasPrefix(s, "{") {
		var one apiDay
		if e := json.Unmarshal(b, &one); e != nil {
			return nil, e
		}
		days = []apiDay{one}
	} else if !strings.HasPrefix(s, "[") || json.Unmarshal(b, &days) != nil {
		return nil, errors.New("неизвестный формат расписания ИТМО")
	}
	rows := []Lesson{}
	for _, group := range days {
		if len(group.Date) < 10 {
			return nil, errors.New("нет даты в расписании ИТМО")
		}
		if group.Date[:10] != day {
			continue
		}
		for _, v := range group.Lessons {
			start := clock(v.Start, v.Date)
			end := clock(v.End, v.DateEnd)
			begins, e := time.ParseInLocation("2006-01-02 15:04", day+" "+start, moscow)
			if e != nil || v.ID <= 0 {
				return nil, errors.New("некорректное занятие в расписании ИТМО")
			}
			rows = append(rows, Lesson{v.Signed, "", v.ID, v.Name, v.Room, day, start, end, begins, v.Available, v.Limit, v.Can.Yes, v.Can.Reasons})
		}
	}
	return rows, nil
}

type demoSource struct {
	mu     sync.Mutex
	opened map[string]bool
}

func (d *demoSource) schedule(ctx context.Context, day string) ([]Lesson, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	date, e := time.ParseInLocation("2006-01-02", day, moscow)
	if e != nil {
		return nil, e
	}
	names := []string{"Волейбол", "Настольный теннис", "Функциональный тренинг", "Баскетбол", "Бадминтон", "Волейбол"}
	rooms := []string{"Игровой зал", "Зал настольного тенниса", "Тренажёрный зал", "Игровой зал", "Малый зал", "Игровой зал"}
	hours := []int{8, 10, 12, 15, 18, 21}
	seats := []int{0, 3, 0, 2, 0, 0}
	limits := []int{20, 12, 16, 20, 14, 20}
	out := []Lesson{}
	for i, name := range names {
		t := date.Add(time.Duration(hours[i]) * time.Hour)
		n := seats[i]
		id := i + 1
		if d.opened[day+":"+strconv.Itoa(id)] {
			n = 1
		}
		out = append(out, Lesson{false, "", id, name, rooms[i], day, t.Format("15:04"), t.Add(90 * time.Minute).Format("15:04"), t, n, limits[i], n > 0, nil})
	}
	return out, nil
}
func (d *demoSource) open(day string, id int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.opened[day+":"+strconv.Itoa(id)] = true
}
