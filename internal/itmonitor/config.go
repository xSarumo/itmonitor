package itmonitor

import (
	"bufio"
	"bytes"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

var moscow = func() *time.Location {
	z, e := time.LoadLocation("Europe/Moscow")
	if e != nil {
		panic(e)
	}
	return z
}()

const pollInterval = 3 * time.Second
const followupDelay = 90 * time.Second

type config struct {
	firebase                                                                           string
	demo                                                                               bool
	addr, password, refresh, botToken, sport, building, buildingName, dataDir, envPath string
	chat                                                                               int64
}

func loadConfig(path string) (config, error) {
	c := config{envPath: path}
	raw, e := os.ReadFile(path)
	if e != nil {
		return c, e
	}
	vals := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 4096), 256<<10)
	for sc.Scan() {
		s := strings.TrimSpace(sc.Text())
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		k, v, ok := strings.Cut(s, "=")
		if !ok {
			return c, errors.New("ошибка строки в .env")
		}
		k = strings.TrimSpace(k)
		if _, dup := vals[k]; dup {
			return c, errors.New("повтор ключа в .env")
		}
		vals[k] = strings.TrimSpace(v)
	}
	if e = sc.Err(); e != nil {
		return c, e
	}
	c.demo, e = strconv.ParseBool(vals["DEMO_MODE"])
	if e != nil {
		return c, errors.New("проверьте DEMO_MODE")
	}
	c.firebase = vals["FCM_SERVICE_ACCOUNT_B64"]
	c.addr = vals["LISTEN_ADDR"]
	c.password = vals["WEB_PASSWORD"]
	c.refresh = vals["REFRESH_TOKEN"]
	c.botToken = vals["TELEGRAM_BOT_TOKEN"]
	c.sport = vals["SPORT_TYPE_ID"]
	c.building = vals["BUILDING_ID"]
	c.buildingName = vals["BUILDING_NAME"]
	c.dataDir = vals["DATA_DIR"]
	host, _, e := net.SplitHostPort(c.addr)
	if e != nil {
		return c, errors.New("проверьте LISTEN_ADDR")
	}
	if (!c.demo || (host != "localhost" && !net.ParseIP(host).IsLoopback())) && len(c.password) < 12 {
		return c, errors.New("WEB_PASSWORD должен содержать минимум 12 символов")
	}
	if c.sport == "" || c.building == "" || c.buildingName == "" || c.dataDir == "" {
		return c, errors.New("проверьте SPORT_TYPE_ID, BUILDING_ID, BUILDING_NAME и DATA_DIR")
	}
	if vals["TELEGRAM_CHAT_ID"] != "" {
		c.chat, e = strconv.ParseInt(vals["TELEGRAM_CHAT_ID"], 10, 64)
		if e != nil || c.chat <= 0 || c.botToken == "" {
			return c, errors.New("задайте TELEGRAM_BOT_TOKEN и числовой TELEGRAM_CHAT_ID личного чата")
		}
	}
	return c, nil
}

// The temporary file lives on the same filesystem as its destination.
func atomicWrite(path string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".write-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), path)
}
func saveRefresh(path, token string) error {
	if strings.ContainsAny(token, "\r\n") || token == "" {
		return errors.New("некорректный refresh-токен")
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	lines := strings.Split(string(raw), "\n")
	for i, line := range lines {
		k, _, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(k) == "REFRESH_TOKEN" {
			lines[i] = "REFRESH_TOKEN=" + token
			return atomicWrite(path, []byte(strings.Join(lines, "\n")))
		}
	}
	return atomicWrite(path, []byte(strings.TrimRight(string(raw), "\n")+"\nREFRESH_TOKEN="+token+"\n"))
}
