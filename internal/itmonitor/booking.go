package itmonitor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type sportType struct {
	ID    int    `json:"id"`
	Value string `json:"value"`
}

var errBookingBadRequest = errors.New("ИТМО вернул HTTP 400")

func unwrap(raw []byte) ([]byte, error) {
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		return raw, nil
	}
	var reply struct {
		Code    *int            `json:"error_code"`
		Message string          `json:"error_message"`
		Result  json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	if reply.Code == nil {
		return raw, nil
	}
	if *reply.Code != 0 {
		return nil, fmt.Errorf("ИТМО (%d): %s", *reply.Code, reply.Message)
	}
	if reply.Result == nil {
		return nil, errors.New("в ответе ИТМО отсутствует result")
	}
	return reply.Result, nil
}

func (a *live) sports(ctx context.Context) ([]sportType, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if time.Now().Before(a.backoff) {
		return nil, errors.New("ИТМО временно ограничил запросы")
	}
	if err := a.credentials(ctx); err != nil {
		return nil, err
	}
	raw, _, err := a.request(ctx, http.MethodGet, strings.TrimSuffix(a.scheduleURL, "/sign/schedule")+"/sport_types", "")
	if err != nil {
		return nil, err
	}
	raw, err = unwrap(raw)
	if err != nil {
		return nil, err
	}
	types := []sportType{}
	err = json.Unmarshal(raw, &types)
	return types, err
}

func (a *live) booking(ctx context.Context, target Lesson, cancel bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if time.Now().Before(a.backoff) {
		return errors.New("ИТМО временно ограничил запросы")
	}
	if err := a.credentials(ctx); err != nil {
		return err
	}
	base := strings.TrimSuffix(a.scheduleURL, "/schedule")
	url := a.scheduleURL + "/lessons"
	method := http.MethodPost
	if cancel {
		method = http.MethodDelete
	}
	defer clear(a.cache)
	raw, status, err := a.request(ctx, method, url, fmt.Sprintf("[%d]", target.ID))
	if !cancel && status == http.StatusBadRequest {
		return errBookingBadRequest
	}
	if err != nil {
		return err
	}
	var ack struct {
		Code    *int   `json:"error_code"`
		Message string `json:"error_message"`
	}
	if json.Unmarshal(raw, &ack) != nil || ack.Code == nil {
		return errors.New("ИТМО не подтвердил операцию")
	}
	if *ack.Code != 0 {
		return fmt.Errorf("ИТМО (%d): %s", *ack.Code, ack.Message)
	}

	raw, _, err = a.request(ctx, http.MethodGet, base+"/chosen", "")
	if err != nil {
		return fmt.Errorf("не удалось проверить список записей: %w", err)
	}
	result, err := unwrap(raw)
	if err != nil {
		return fmt.Errorf("не удалось проверить список записей: %w", err)
	}
	var sections []struct {
		Name   string `json:"section_name"`
		Groups []struct {
			Lessons []struct {
				ID     int       `json:"id"`
				Starts time.Time `json:"date_start"`
			} `json:"lessons"`
		} `json:"lesson_groups"`
	}
	if json.Unmarshal(result, &sections) != nil || sections == nil {
		return errors.New("ИТМО вернул некорректный список записей")
	}
	for _, section := range sections {
		for _, group := range section.Groups {
			for _, lesson := range group.Lessons {
				if lesson.ID == target.ID {
					if cancel {
						return errors.New("ИТМО не подтвердил отмену записи")
					}
					if section.Name != target.Name || !lesson.Starts.Equal(target.Begins) {
						return errors.New("ИТМО вернул другое занятие в списке записей")
					}
					return nil
				}
			}
		}
	}
	if cancel {
		return nil
	}
	return errors.New("ИТМО не подтвердил запись")
}
