package itmonitor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"
)

const (
	watching = "watching"
	found    = "found"
	asking   = "asking"
	done     = "done"
	expired  = "expired"
	review   = "review"

	bookingRetries    = 3
	bookingRetryDelay = 500 * time.Millisecond
)

var errStale = errors.New("подписка уже изменилась, обновите список")

type Watch struct {
	Auto         bool      `json:"auto,omitempty"`
	BookingError string    `json:"bookingError,omitempty"`
	ID           string    `json:"id"`
	Lesson       Lesson    `json:"lesson"`
	Phase        string    `json:"phase"`
	Cycle        int       `json:"cycle"`
	FoundAt      time.Time `json:"foundAt"`
	AlertSent    time.Time `json:"alertSent"`
	QuestionSent bool      `json:"questionSent"`
}

func (w Watch) autoPending() bool {
	return w.Auto && w.BookingError == "" &&
		(w.Phase == watching || w.Phase == review || w.Phase == found || w.Phase == asking)
}

type diskState struct {
	Watches []Watch `json:"watches"`
}
type store struct {
	sync.Mutex
	path  string
	state diskState
}

func openStore(path string) (*store, error) {
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return nil, e
	}
	s := &store{path: path, state: diskState{[]Watch{}}}
	b, e := os.ReadFile(path)
	if errors.Is(e, os.ErrNotExist) {
		return s, nil
	}
	if e != nil {
		return nil, e
	}
	if e = json.Unmarshal(b, &s.state); e != nil {
		return nil, e
	}
	return s, nil
}
func (s *store) list() []Watch {
	s.Lock()
	defer s.Unlock()
	return append([]Watch{}, s.state.Watches...)
}
func (s *store) change(f func(*[]Watch) error) error {
	s.Lock()
	defer s.Unlock()
	next := diskState{append([]Watch{}, s.state.Watches...)}
	if e := f(&next.Watches); e != nil {
		return e
	}
	b, e := json.Marshal(next)
	if e != nil {
		return e
	}
	if e = atomicWrite(s.path, b); e != nil {
		return e
	}
	s.state = next
	return nil
}
func (s *store) edit(id string, f func(*Watch) error) error {
	return s.change(func(items *[]Watch) error {
		for i := range *items {
			w := &(*items)[i]
			if w.ID == id {
				return f(w)
			}
		}
		return errStale
	})
}
func (s *store) add(l Lesson) error { return s.addMode(l, false) }
func (s *store) addMode(l Lesson, auto bool) error {
	return s.change(func(items *[]Watch) error {
		for _, w := range *items {
			if w.Lesson.Day == l.Day && w.Lesson.ID == l.ID {
				if w.Auto != auto {
					return errors.New("на это занятие уже есть подписка")
				}
				return nil
			}
		}
		var id [8]byte
		if _, e := rand.Read(id[:]); e != nil {
			return e
		}
		*items = append([]Watch{{ID: hex.EncodeToString(id[:]), Lesson: l, Auto: auto, Phase: watching, Cycle: 1}}, *items...)
		return nil
	})
}
func (s *store) remove(id string) error {
	return s.change(func(items *[]Watch) error {
		for i, w := range *items {
			if w.ID == id {
				*items = append((*items)[:i], (*items)[i+1:]...)
				return nil
			}
		}
		return errStale
	})
}
func (s *store) answer(id string, cycle int, yes bool) error {
	return s.edit(id, func(w *Watch) error {
		if w.Phase != asking || w.Cycle != cycle {
			return errStale
		}
		if yes {
			w.Phase = done
			return nil
		}
		w.Cycle++
		w.FoundAt = time.Time{}
		w.AlertSent = time.Time{}
		w.QuestionSent = false
		w.Phase = watching
		return nil
	})
}

type checkStatus struct {
	At    time.Time `json:"at"`
	Error string    `json:"error,omitempty"`
}
type app struct {
	bookingMu sync.Mutex
	assets    fs.FS
	push      *pushStore
	c         config
	src       source
	s         *store
	mu        sync.Mutex
	checks    map[string]checkStatus
}

func (a *app) check(day string, at time.Time, e error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := checkStatus{At: at}
	if e != nil {
		c.Error = e.Error()
	}
	a.checks[day] = c
}
func (a *app) status() map[string]checkStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := map[string]checkStatus{}
	for k, v := range a.checks {
		c[k] = v
	}
	return c
}
func validDay(day string, now time.Time) bool {
	_, e := time.ParseInLocation("2006-01-02", day, moscow)
	if e != nil {
		return false
	}
	today := now.In(moscow).Format("2006-01-02")
	return day >= today
}
func (a *app) lessons(ctx context.Context, day string) ([]Lesson, error) {
	return a.filteredLessons(ctx, day, "")
}
func (a *app) filteredLessons(ctx context.Context, day, sport string) ([]Lesson, error) {
	if !validDay(day, time.Now()) {
		return nil, errors.New("выберите сегодняшнюю или будущую дату")
	}
	var rows []Lesson
	var e error
	if account, ok := a.src.(*live); ok && sport != "" {
		if sport != "all" {
			id, err := strconv.Atoi(sport)
			if err != nil || id <= 0 {
				return nil, errors.New("некорректный вид спорта")
			}
		}
		rows, e = account.filtered(ctx, day, sport)
	} else {
		rows, e = a.src.schedule(ctx, day)
	}
	if e != nil {
		return nil, e
	}
	out := append([]Lesson{}, rows...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Begins.Before(out[j].Begins) })
	return out, nil
}
func (a *app) subscribe(ctx context.Context, day string, id int) error {
	return a.subscribeMode(ctx, action{Day: day, LessonID: id})
}
func (a *app) removeWatch(id string) error {
	a.bookingMu.Lock()
	defer a.bookingMu.Unlock()
	return a.s.remove(id)
}
func (a *app) subscribeMode(ctx context.Context, act action) error {
	if _, ok := a.src.(*live); act.Auto && !ok {
		return errors.New("автозапись доступна в рабочем режиме")
	}
	rows, e := a.filteredLessons(ctx, act.Day, act.Sport)
	if e != nil {
		return e
	}
	l, ok := uniqueLesson(rows, act.LessonID)
	if !ok || !l.Begins.After(time.Now()) {
		return errors.New("занятие уже началось, исчезло из расписания или указано неоднозначно")
	}
	if (act.LessonName != "" && act.LessonName != l.Name) || (act.LessonStart != "" && act.LessonStart != l.Start) {
		return errors.New("занятие изменилось, обновите расписание")
	}
	if act.Auto && l.Signed {
		return errors.New("вы уже записаны на это занятие")
	}
	return a.s.addMode(l, act.Auto)
}

func uniqueLesson(rows []Lesson, id int) (Lesson, bool) {
	var match Lesson
	for _, l := range rows {
		if l.ID != id {
			continue
		}
		if match.ID != 0 {
			return Lesson{}, false
		}
		match = l
	}
	return match, match.ID != 0
}

func checkWrite(e error) {
	if e != nil && !errors.Is(e, errStale) {
		log.Printf("Не удалось сохранить изменения: %v", e)
	}
}
func (a *app) tick(ctx context.Context, now time.Time) {
	type query struct{ day, sport string }
	groups := map[query][]Watch{}
	for _, w := range a.s.list() {
		switch {
		case w.Phase == watching || w.autoPending():
			if w.Lesson.Begins.After(now) {
				key := query{w.Lesson.Day, w.Lesson.SportFilter}
				groups[key] = append(groups[key], w)
				continue
			}
			checkWrite(a.transition(w, expired, now, nil))
		case w.Phase == found:
			if !now.Before(w.FoundAt.Add(followupDelay)) {
				checkWrite(a.transition(w, asking, now, nil))
			}
		}
	}
	for key, items := range groups {
		rows, e := a.filteredLessons(ctx, key.day, key.sport)
		a.check(key.day, now, e)
		if e != nil {
			continue
		}
		for _, w := range items {
			l, ok := uniqueLesson(rows, w.Lesson.ID)
			ok = ok && l.Name == w.Lesson.Name && l.Begins.Equal(w.Lesson.Begins)
			if ok && w.autoPending() {
				a.tryAuto(ctx, w, l, now)
				continue
			}
			if ok && l.Available > 0 && l.Begins.After(now) {
				checkWrite(a.transition(w, found, now, &l))
			}
		}
	}
}
func (a *app) transition(snapshot Watch, next string, now time.Time, l *Lesson) error {
	return a.updateWatch(snapshot, func(w *Watch) {
		w.Phase = next
		if next == found {
			w.FoundAt = now
			w.Lesson = *l
		}
	})
}

func (a *app) updateWatch(snapshot Watch, update func(*Watch)) error {
	return a.s.edit(snapshot.ID, func(w *Watch) error {
		if w.Phase != snapshot.Phase || w.Cycle != snapshot.Cycle {
			return errStale
		}
		update(w)
		return nil
	})
}

func (a *app) monitor(ctx context.Context) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		a.tick(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *app) tryAuto(ctx context.Context, w Watch, l Lesson, now time.Time) {
	account, ok := a.src.(*live)
	if !ok {
		return
	}
	a.bookingMu.Lock()
	defer a.bookingMu.Unlock()
	if l.Signed {
		checkWrite(a.transition(w, done, now, nil))
		return
	}
	if !l.Begins.After(time.Now()) {
		return
	}
	if w.Phase == review {
		a.bookingFailed(w, l, now, errors.New("результат предыдущей попытки не подтверждён"))
		return
	}
	if l.Available <= 0 || !l.CanSign {
		if w.Phase == watching && l.Available > 0 {
			checkWrite(a.transition(w, found, now, &l))
		}
		return
	}
	// Persist the pending operation before sending it. Reconcile with the
	// schedule if the response is lost, without submitting a duplicate.
	if err := a.transition(w, review, now, nil); err != nil {
		checkWrite(err)
		return
	}
	previousPhase := w.Phase
	w.Phase = review
	for attempt := 0; ; attempt++ {
		err := account.booking(ctx, l, false)
		switch {
		case err == nil:
			checkWrite(a.transition(w, done, now, nil))
			return
		case !errors.Is(err, errBookingBadRequest) || attempt == bookingRetries:
			a.bookingFailed(w, l, now, err)
			return
		}

		select {
		case <-ctx.Done():
			checkWrite(a.transition(w, previousPhase, now, nil))
			return
		case <-time.After(bookingRetryDelay):
		}
		rows, err := account.loadSchedule(ctx, l.Day, l.SportFilter, true)
		if err != nil {
			a.bookingFailed(w, l, now, err)
			return
		}
		next, ok := uniqueLesson(rows, l.ID)
		if !ok || next.Name != l.Name || !next.Begins.Equal(l.Begins) || !next.Begins.After(time.Now()) {
			checkWrite(a.transition(w, previousPhase, now, nil))
			return
		}
		if next.Signed {
			checkWrite(a.transition(w, done, now, nil))
			return
		}
		if next.Available <= 0 || !next.CanSign {
			checkWrite(a.transition(w, previousPhase, now, nil))
			return
		}
		l = next
	}
}

func (a *app) bookingFailed(w Watch, l Lesson, now time.Time, err error) {
	checkWrite(a.updateWatch(w, func(current *Watch) {
		current.Phase = found
		current.BookingError = err.Error()
		current.Lesson = l
		if current.FoundAt.IsZero() {
			current.FoundAt = now
		}
	}))
}
