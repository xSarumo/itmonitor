package itmonitor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type button struct {
	Text string `json:"text"`
	Data string `json:"callback_data,omitempty"`
	URL  string `json:"url,omitempty"`
}
type chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}
type message struct {
	ID   int64  `json:"message_id"`
	Chat chat   `json:"chat"`
	Text string `json:"text"`
}
type update struct {
	ID       int64    `json:"update_id"`
	Message  *message `json:"message"`
	Callback *struct {
		ID   string `json:"id"`
		Data string `json:"data"`
		From struct {
			ID int64 `json:"id"`
		} `json:"from"`
		Message *message `json:"message"`
	} `json:"callback_query"`
}
type bot struct {
	loginUntil time.Time // Accessed only by the sequential update handler.
	a          *app
	client     *http.Client
	base       string
}

func (b *bot) call(ctx context.Context, method string, payload any, out any) error {
	raw, e := json.Marshal(payload)
	if e != nil {
		return e
	}
	req, e := http.NewRequestWithContext(ctx, "POST", b.base+"/"+method, bytes.NewReader(raw))
	if e != nil {
		return errors.New("некорректный адрес Telegram")
	}
	req.Header.Set("Content-Type", "application/json")
	r, e := b.client.Do(req)
	if e != nil {
		return errors.New("Telegram недоступен")
	}
	defer r.Body.Close()
	var resp struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Params struct {
			Wait int `json:"retry_after"`
		} `json:"parameters"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&resp) != nil || !resp.OK {
		if resp.Params.Wait > 0 {
			sleep(ctx, time.Duration(resp.Params.Wait)*time.Second)
		}
		return fmt.Errorf("ошибка Telegram (HTTP %d)", r.StatusCode)
	}
	if out != nil {
		return json.Unmarshal(resp.Result, out)
	}
	return nil
}
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
func (b *bot) send(ctx context.Context, text string, keys [][]button) error {
	p := map[string]any{"chat_id": b.a.c.chat, "text": text}
	if len(keys) > 0 {
		p["reply_markup"] = map[string]any{"inline_keyboard": keys}
	}
	return b.call(ctx, "sendMessage", p, nil)
}
func btn(t, data string) button { return button{Text: t, Data: data} }
func label(l Lesson) string {
	return fmt.Sprintf("%s · %s, %s–%s · %s", l.Name, l.Day, l.Start, l.End, l.Room)
}
func phaseLabel(p string) string {
	return map[string]string{watching: "Ищу место", found: "Место появилось", asking: "Жду ответа", done: "Запись подтверждена", expired: "Занятие началось", review: "Проверьте запись в ИТМО"}[p]
}
func answers(w Watch) []button {
	suffix := fmt.Sprintf(" %s %d", w.ID, w.Cycle)
	return []button{btn("Да, успел", "yes"+suffix), btn("Нет, продолжить", "no"+suffix)}
}
func (b *bot) dates(ctx context.Context) error {
	keys := [][]button{}
	now := time.Now().In(moscow)
	for i := 0; i < 7; i++ {
		d := now.AddDate(0, 0, i)
		if i%3 == 0 {
			keys = append(keys, []button{})
		}
		keys[len(keys)-1] = append(keys[len(keys)-1], btn(d.Format("02.01"), "day "+d.Format("2006-01-02")))
	}
	keys = append(keys, []button{btn("Мои подписки", "list")})
	return b.send(ctx, "Выберите дату · "+b.a.c.buildingName+"\nДля другой даты отправьте /day ГГГГ-ММ-ДД.", keys)
}
func (b *bot) day(ctx context.Context, day string) error {
	rows, e := b.a.lessons(ctx, day)
	if e != nil {
		if account, ok := b.a.src.(*live); ok && account.needsToken.Load() {
			return b.promptToken(ctx)
		}
		return b.send(ctx, e.Error(), nil)
	}
	keys := [][]button{}
	for _, l := range rows {
		if l.Begins.After(time.Now()) {
			title := fmt.Sprintf("%s · %s · мест: %d", l.Start, l.Name, l.Available)
			if l.Signed {
				title += " · вы записаны"
			}
			keys = append(keys, []button{btn(title, fmt.Sprintf("sub %s %d", day, l.ID))})
		}
	}
	msg := "Нажмите на занятие для подписки"
	if len(keys) == 0 {
		msg = "На эту дату предстоящих занятий нет"
	}
	for len(keys) > 40 {
		if e = b.send(ctx, msg, keys[:40]); e != nil {
			return e
		}
		keys = keys[40:]
	}
	keys = append(keys, []button{btn("Выбрать дату", "dates")})
	return b.send(ctx, day+" · "+b.a.c.buildingName+"\n"+msg, keys)
}
func (b *bot) list(ctx context.Context) error {
	items := b.a.s.list()
	if len(items) == 0 {
		return b.send(ctx, "Подписок пока нет.", [][]button{{btn("Выбрать занятие", "dates")}})
	}
	for _, w := range items {
		keys := [][]button{}
		if w.Phase == asking {
			keys = append(keys, answers(w))
		}
		keys = append(keys, []button{btn("Убрать из списка", "del "+w.ID)})
		if e := b.send(ctx, label(w.Lesson)+"\n"+phaseLabel(w.Phase), keys); e != nil {
			return e
		}
	}
	return nil
}
func (b *bot) promptToken(ctx context.Context) error {
	if _, ok := b.a.src.(*live); !ok {
		return b.send(ctx, "Включён деморежим. Задайте DEMO_MODE=false и WEB_PASSWORD в .env и перезапустите приложение.", nil)
	}
	if e := b.send(ctx, "Пришлите refresh-токен вашего аккаунта ИТМО отдельным сообщением в этот личный чат. Запрос действует 5 минут. Для отмены отправьте /cancel.", nil); e != nil {
		return e
	}
	b.loginUntil = time.Now().Add(5 * time.Minute)
	return nil
}
func (b *bot) receiveToken(ctx context.Context, m *message) error {
	until := b.loginUntil
	b.loginUntil = time.Time{}
	note := ""
	if e := b.call(ctx, "deleteMessage", map[string]any{"chat_id": m.Chat.ID, "message_id": m.ID}, nil); e != nil {
		note = "\nTelegram не подтвердил удаление сообщения с токеном. Удалите его вручную."
	}
	if time.Now().After(until) {
		return b.send(ctx, "Время ввода истекло. Начните снова командой /login."+note, nil)
	}
	account := b.a.src.(*live)
	if e := account.connect(ctx, m.Text); e != nil {
		return b.send(ctx, e.Error()+". Для повторного ввода отправьте /login."+note, nil)
	}
	return b.send(ctx, "ИТМО подключён. Можно выбирать занятия."+note, [][]button{{btn("Выбрать дату", "dates")}})
}
func (b *bot) handle(ctx context.Context, u update) error {
	if m := u.Message; m != nil && m.Chat.Type == "private" && strings.TrimSpace(m.Text) == "/id" {
		return b.call(ctx, "sendMessage", map[string]any{"chat_id": m.Chat.ID, "text": fmt.Sprintf("Ваш TELEGRAM_CHAT_ID: %d", m.Chat.ID)}, nil)
	}
	if b.a.c.chat == 0 {
		return nil
	}
	var cmd string
	if cb := u.Callback; cb != nil {
		if cb.From.ID != b.a.c.chat || cb.Message == nil || cb.Message.Chat.Type != "private" || cb.Message.Chat.ID != b.a.c.chat {
			return nil
		}
		if e := b.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": cb.ID}, nil); e != nil {
			log.Print(e)
		}
		cmd = cb.Data
	} else if m := u.Message; m != nil && m.Chat.Type == "private" && m.Chat.ID == b.a.c.chat {
		cmd = strings.TrimSpace(m.Text)
		if !b.loginUntil.IsZero() && cmd != "" && !strings.HasPrefix(cmd, "/") {
			return b.receiveToken(ctx, m)
		}
		if strings.HasPrefix(cmd, "/") {
			b.loginUntil = time.Time{}
		}
	} else {
		return nil
	}
	f := strings.Fields(cmd)
	if len(f) == 0 {
		return nil
	}
	switch f[0] {
	case "/login":
		return b.promptToken(ctx)
	case "/cancel":
		b.loginUntil = time.Time{}
		return b.send(ctx, "Ввод токена отменён.", nil)
	case "/start", "/schedule", "dates":
		if account, ok := b.a.src.(*live); ok && account.needsToken.Load() {
			return b.promptToken(ctx)
		}
		return b.dates(ctx)
	case "/list", "list":
		return b.list(ctx)
	case "/day", "day":
		if len(f) == 2 {
			return b.day(ctx, f[1])
		}
	case "sub":
		if len(f) == 3 {
			id, _ := strconv.Atoi(f[2])
			if e := b.a.subscribe(ctx, f[1], id); e != nil {
				return b.send(ctx, e.Error(), nil)
			}
			return b.send(ctx, "Подписка сохранена.", [][]button{{btn("Мои подписки", "list")}})
		}
	case "del":
		if len(f) == 2 {
			if e := b.a.removeWatch(f[1]); e != nil {
				return b.send(ctx, e.Error(), nil)
			}
			return b.send(ctx, "Подписка удалена.", nil)
		}
	case "yes", "no":
		if len(f) == 3 {
			v, _ := strconv.Atoi(f[2])
			yes := f[0] == "yes"
			if e := b.a.s.answer(f[1], v, yes); e != nil {
				return b.send(ctx, e.Error(), nil)
			}
			msg := "Снова проверяю места."
			if yes {
				msg = "Готово, мониторинг завершён."
			}
			return b.send(ctx, msg, nil)
		}
	}
	return b.send(ctx, "/login — подключить ИТМО\n/schedule — выбрать занятие\n/day ГГГГ-ММ-ДД — расписание\n/list — мои подписки", nil)
}
func (b *bot) poll(ctx context.Context) {
	var offset int64
	for ctx.Err() == nil {
		var ups []update
		e := b.call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": 25, "allowed_updates": []string{"message", "callback_query"}}, &ups)
		if e != nil {
			if ctx.Err() != nil {
				return
			}
			log.Print(e)
			sleep(ctx, 4*time.Second)
			continue
		}
		for _, u := range ups {
			if e = b.handle(ctx, u); e != nil {
				log.Print(e)
			}
			offset = u.ID + 1
		}
	}
}
func (b *bot) deliver(ctx context.Context, now time.Time) error {
	for _, w := range b.a.s.list() {
		if w.Phase != found && w.Phase != asking {
			continue
		}
		alert := w.AlertSent.IsZero()
		if alert {
			l := w.Lesson
			msg := "Появилось место!\n" + label(l) + "\n" + b.a.c.buildingName
			if !l.CanSign {
				msg += "\nИТМО указывает ограничения на запись. " + strings.Join(l.Reasons, ", ")
			}
			if e := b.send(ctx, msg, [][]button{{{Text: "Открыть мой ИТМО", URL: "https://my.itmo.ru/"}}}); e != nil {
				return e
			}
		} else if w.Phase == asking && !w.QuestionSent && !now.Before(w.AlertSent.Add(followupDelay)) {
			if e := b.send(ctx, label(w.Lesson)+"\nУспел записаться?", [][]button{answers(w)}); e != nil {
				return e
			}
		} else {
			continue
		}
		e := b.a.s.edit(w.ID, func(curr *Watch) error {
			if curr.Cycle != w.Cycle || (curr.Phase != found && curr.Phase != asking) {
				return errStale
			}
			if alert {
				curr.AlertSent = time.Now()
			} else {
				curr.QuestionSent = true
			}
			return nil
		})
		if e != nil && !errors.Is(e, errStale) {
			return e
		}
	}
	return nil
}
func (b *bot) notify(ctx context.Context) {
	for ctx.Err() == nil {
		if e := b.deliver(ctx, time.Now()); e != nil {
			log.Print(e)
			sleep(ctx, 7*time.Second)
		}
		sleep(ctx, time.Second)
	}
}
