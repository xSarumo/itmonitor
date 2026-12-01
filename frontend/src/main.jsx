import React, { useCallback, useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import {
  Bell,
  BellRing,
  CalendarDays,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Clock3,
  ExternalLink,
  MapPin,
  Plus,
  Radio,
  Send,
  Timer,
  Trash2,
  X,
} from "lucide-react";
import "./style.css";
import AccountForm from "./AccountForm";

const phases = {
  watching: "Ищем место",
  found: "Место появилось",
  asking: "Ждём ответа",
  review: "Проверьте результат автозаписи",
  done: "Запись подтверждена",
  expired: "Занятие началось",
};
function iso(d) {
  return d.toISOString().slice(0, 10);
}
function shift(day, n) {
  const d = new Date(day + "T12:00:00Z");
  d.setUTCDate(d.getUTCDate() + n);
  return iso(d);
}
function format(day, opts) {
  return new Date(day + "T12:00:00Z").toLocaleDateString("ru-RU", {
    ...opts,
    timeZone: "Europe/Moscow",
  });
}
const moscowToday = () =>
  new Intl.DateTimeFormat("sv-SE", { timeZone: "Europe/Moscow" }).format(
    new Date(),
  );
async function api(path, body, signal) {
  const r = await fetch("/api/" + path, {
    signal,
    cache: "no-store",
    ...(body
      ? {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(body),
        }
      : {}),
  });
  const data = await r.json().catch(() => null);
  if (!r.ok || !data)
    throw Error(data?.error || "Не удалось связаться с сервером");
  return data;
}
function Brand() {
  return (
    <div className="brand">
      <img className="brand-mark" src="/itmonitor-mark.svg" alt="" />
      <b>itmonitor</b>
      <span className="brand-line" />
      <span className="brand-sub">Спорт ИТМО</span>
    </div>
  );
}
function Banner({ subs, building }) {
  return (
    <section className="banner">
      <div className="banner-content">
        <span className="eyebrow">
          <Radio size={17} /> СПОРТИВНЫЙ МОНИТОР
        </span>
        <h1>{subs ? "Мои подписки" : "Расписание занятий"}</h1>
        <span className="campus">
          <MapPin size={16} />
          {building}
        </span>
      </div>
      <div className="track-art" aria-hidden="true">
        <div className="oval">
          {Array.from({ length: 7 }, (_, i) => (
            <i key={i} style={{ inset: i * 14 }} />
          ))}
        </div>
        <div className="finish" />
      </div>
    </section>
  );
}
function DateStrip({ day, today, pick }) {
  const [base, setBase] = useState(day);
  const end = "9999-12-31";
  useEffect(() => {
    if (day < base || day > shift(base, 6)) setBase(day);
  }, [day, base]);
  function move(n) {
    let next = shift(base, n);
    next = next < today ? today : next > end ? end : next;
    setBase(next);
    pick(next);
  }
  return (
    <div className="date-block">
      <div className="section-head">
        <h2>
          {format(day, { month: "long", year: "numeric" }).replace(/ г\.$/, "")}
        </h2>
        <label className="calendar-btn" title="Выбрать дату">
          <CalendarDays size={16} /> Календарь
          <input
            type="date"
            aria-label="Выбрать дату"
            value={day}
            min={today}
            max={end}
            onChange={(e) => {
              if (e.target.value >= today && e.target.value <= end)
                pick(e.target.value);
            }}
          />
        </label>
      </div>
      <div className="strip">
        <button
          className="step"
          aria-label="Предыдущая неделя"
          disabled={base <= today}
          onClick={() => move(-7)}
        >
          <ChevronLeft />
        </button>
        <div className="week">
          {Array.from({ length: 7 }, (_, i) => shift(base, i)).map((d) => (
            <button
              key={d}
              disabled={d > end}
              aria-pressed={day === d}
              className={"day " + (day === d ? "selected" : "")}
              onClick={() => pick(d)}
            >
              <span>{format(d, { weekday: "short" })}</span>
              <b>{Number(d.slice(-2))}</b>
            </button>
          ))}
        </div>
        <button
          className="step"
          aria-label="Следующая неделя"
          disabled={shift(base, 7) > end && shift(base, 6) >= end}
          onClick={() => move(7)}
        >
          <ChevronRight />
        </button>
      </div>
    </div>
  );
}
function WatchCard({ w, act, demo, busy, checks }) {
  const l = w.lesson;
  const active = ["watching", "found", "asking"].includes(w.phase);
  return (
    <article className={"watch phase-" + w.phase}>
      <div className="watch-top">
        <span className="status">
          {w.phase === "watching" ? (
            <Radio size={15} />
          ) : w.phase === "done" ? (
            <Check size={15} />
          ) : (
            <Bell size={15} />
          )}{" "}
          {phases[w.phase]}{w.auto && w.phase === "watching" && " · автозапись"}
        </span>
        <button
          disabled={busy}
          className="icon-button"
          aria-label={"Удалить подписку на " + l.name}
          title="Удалить подписку"
          onClick={() => act("remove", { id: w.id })}
        >
          <Trash2 size={16} />
        </button>
      </div>
      <h3>{l.name}</h3>
      <p>
        {format(l.day, { day: "numeric", month: "long" })} · {l.start}–{l.end} ·{" "}
        {l.room}
      </p>
      {w.phase === "review" && <p>Проверьте запись в личном кабинете ИТМО. Для новой попытки удалите подписку и создайте её снова.</p>}
      {w.phase === "watching" && checks[l.day]?.error && (
        <p className="warn">{checks[l.day].error}. Проверим снова.</p>
      )}
      {w.phase === "watching" && demo && (
        <button
          disabled={busy}
          className="text-button"
          onClick={() =>
            act("demo-open", { id: w.id }, "Тестовое место открыто")
          }
        >
          Открыть тестовое место
        </button>
      )}
      {(w.phase === "found" || w.phase === "asking" || w.phase === "review") && (
        <>
          <a
            className="text-button"
            href="https://my.itmo.ru/"
            target="_blank"
            rel="noreferrer"
          >
            Открыть мой ИТМО <ExternalLink size={14} />
          </a>
          {!l.canSign && (
            <p className="warn">
              {l.reasons?.join(" · ") ||
                "ИТМО указывает ограничения на запись."}
            </p>
          )}
        </>
      )}
      {w.bookingError && <p className="warn">Автозапись не подтверждена. {w.bookingError}</p>}
      {w.phase === "found" && (
        <p>{w.auto && !w.bookingError
          ? "Автозапись включена. Проверяем, когда ИТМО разрешит запись."
          : "Спросим о записи через 90 секунд после уведомления."}</p>
      )}
      {w.phase === "asking" && (
        <>
          <h4>Успел записаться?</h4>
          <div className="answer">
            <button
              disabled={busy}
              className="primary"
              onClick={() =>
                act(
                  "answer",
                  { id: w.id, cycle: w.cycle, yes: true },
                  "Запись подтверждена",
                )
              }
            >
              Да, успел
            </button>
            <button
              disabled={busy}
              className="outline"
              onClick={() =>
                act(
                  "answer",
                  { id: w.id, cycle: w.cycle, yes: false },
                  "Мониторинг продолжен",
                )
              }
            >
              Нет, продолжить
            </button>
          </div>
        </>
      )}
      {!active && w.phase === "done" && <p>Мониторинг завершён.</p>}
    </article>
  );
}
function App() {
  const [state, S] = useState(null),
    [day, D] = useState(moscowToday),
    [tab, T] = useState("schedule"),
    [filter, F] = useState("all"),
    [sport, setSport] = useState("all"),
    [sports, setSports] = useState([]),
    [sportsError, setSportsError] = useState(""),
    [pendingLesson, setPendingLesson] = useState(null),
    [rows, R] = useState([]),
    [loading, L] = useState(true),
    [rowsErr, RE] = useState(""),
    [serverErr, SE] = useState(""),
    [toast, Z] = useState(""),
    [busy, B] = useState(false),
    [version, V] = useState(0),
    [notice, N] = useState(
      () => window.Notification?.permission || "unsupported",
    );
  const [accountOpen, setAccountOpen] = useState(false);
  const canLoadSchedule = !!state && !state.needsToken;
  const subscriptionDialog = useRef(null);
  useEffect(() => {
    if (pendingLesson && !subscriptionDialog.current.open) subscriptionDialog.current.showModal();
  }, [pendingLesson]);
  const seen = useRef(new Set()),
    inAction = useRef(false),
    revision = useRef(0);
  const refresh = useCallback(async () => {
    const id = ++revision.current;
    try {
      const s = await api("state");
      if (id === revision.current) {
        S(s);
        SE("");
        D((d) => (d < s.today ? s.today : d));
      }
    } catch (e) {
      if (id === revision.current) SE(e.message);
    }
  }, []);
  useEffect(() => {
    refresh();
    const t = setInterval(refresh, 2000);
    return () => clearInterval(t);
  }, [refresh]);
  useEffect(() => {
    if (!toast) return;
    const t = setTimeout(() => Z(""), 4500);
    return () => clearTimeout(t);
  }, [toast]);
  useEffect(() => {
    if (!canLoadSchedule || state.demo) return;
    const ctrl = new AbortController();
    api("sports", null, ctrl.signal).then((types) => {
      if (!ctrl.signal.aborted) { setSports(types || []); setSportsError(""); }
    }).catch((e) => { if (!ctrl.signal.aborted) setSportsError(e.message); });
    return () => ctrl.abort();
  }, [canLoadSchedule, state?.demo, version]);
  useEffect(() => {
    if (!canLoadSchedule) return;
    const ctrl = new AbortController();
    let timer;
    async function load(first) {
      if (first) {
        L(true);
        R([]);
        RE("");
      }
      try {
        const r = await api("lessons?" + new URLSearchParams({ day, sport }), null, ctrl.signal);
        if (!ctrl.signal.aborted) {
          R(r);
          RE("");
        }
      } catch (e) {
        if (!ctrl.signal.aborted) RE(e.message);
      } finally {
        if (!ctrl.signal.aborted) {
          L(false);
          timer = setTimeout(() => load(false), 15000);
        }
      }
    }
    load(true);
    return () => {
      ctrl.abort();
      clearTimeout(timer);
    };
  }, [day, sport, version, canLoadSchedule]);
  useEffect(() => {
    for (const w of state?.watches || []) {
      if (!["found", "asking"].includes(w.phase)) continue;
      const key = [w.id, w.cycle, w.phase].join("/");
      if (seen.current.has(key)) continue;
      seen.current.add(key);
      const title =
        w.phase === "found" ? "Появилось место" : "Успел записаться?";
      Z(title + " · " + w.lesson.name);
      if (notice === "granted") {
        try {
          const n = new Notification(title, {
            body: w.lesson.name + " · " + w.lesson.start,
            tag: w.id,
          });
          n.onclick = () => {
            window.focus();
            T("subs");
            n.close();
          };
        } catch {}
      }
    }
  }, [state, notice]);
  async function act(op, data, msg) {
    if (inAction.current) return;
    inAction.current = true;
    B(true);
    try {
      await api(op, data);
      if (msg) Z(msg);
      await refresh();
      if (["demo-open", "cancel-booking"].includes(op)) V((v) => v + 1);
    } catch (e) {
      Z(e.message);
      await refresh();
    } finally {
      inAction.current = false;
      B(false);
    }
  }
  function confirmSubscription(auto) {
    const { lesson, sport } = pendingLesson;
    subscriptionDialog.current.close();
    act("subscribe", { day: lesson.day, lessonId: lesson.id, lessonName: lesson.name, lessonStart: lesson.start, sport, auto },
      auto ? "Автозапись включена" : "Мониторинг включён");
  }
  async function enable() {
    try {
      const v = await Notification.requestPermission();
      N(v);
      if (v !== "granted")
        Z("Уведомления можно разрешить в настройках браузера");
    } catch {
      Z("Браузер не поддерживает системные уведомления");
    }
  }
  const watches = state?.watches || [],
    active = watches.filter((w) =>
      ["watching", "found", "asking"].includes(w.phase),
    ),
    alerts = active.filter((w) => w.phase !== "watching");
  const items = rows.filter(
    (l) =>
      filter === "all" ||
      (filter === "free" ? l.available > 0 : l.available === 0),
  );
  const today = state?.today || moscowToday();
  const canAutoBook = pendingLesson && !state?.demo && !pendingLesson.lesson.signed;
  return (
    <>
      <dialog className="subscription-dialog" ref={subscriptionDialog}
        aria-labelledby="subscription-title" onClose={() => setPendingLesson(null)}>
        {pendingLesson && <>
          <h2 id="subscription-title">{pendingLesson.lesson.name}</h2>
          <p>{format(pendingLesson.lesson.day, { day: "numeric", month: "long" })} · {pendingLesson.lesson.start}–{pendingLesson.lesson.end}</p>
          <p>{canAutoBook ? "Записать тебя, когда появится место?" : "Уведомить, когда появится место?"}</p>
          <div className="subscription-actions">
            <button type="button" autoFocus className="watched" onClick={() => confirmSubscription(false)}>Только уведомить</button>
            {canAutoBook && <button type="button" className="subscribe" onClick={() => confirmSubscription(true)}>
              {pendingLesson.lesson.available > 0 && pendingLesson.lesson.canSign
                ? "Записать при ближайшей проверке" : "Записать автоматически"}
            </button>}
            <button type="button" className="text-button" onClick={() => subscriptionDialog.current.close()}>Отмена</button>
          </div>
        </>}
      </dialog>
      <header>
        <div className="header-inner">
          <Brand />
          {!state?.needsToken && (
            <nav aria-label="Основное меню">
              <button
                className={tab === "schedule" ? "nav-on" : ""}
                onClick={() => {
                  setAccountOpen(false);
                  T("schedule");
                }}
              >
                <CalendarDays />
                Расписание
              </button>
              <button
                className={tab === "subs" ? "nav-on" : ""}
                onClick={() => {
                  setAccountOpen(false);
                  T("subs");
                }}
              >
                <Bell />
                Подписки {active.length > 0 && <em>{active.length}</em>}
              </button>
            </nav>
          )}
          <button
            className="mode"
            disabled={!state || state.needsToken}
            onClick={() => setAccountOpen(true)}
          >
            <span className={state && !state.demo ? "live-dot" : "mode-dot"} />
            {state
              ? state.demo
                ? "Деморежим · Подключить ИТМО"
                : "Аккаунт ИТМО"
              : "Подключение"}
          </button>
        </div>
      </header>
      <main>
        {serverErr && (
          <div role="alert" className="error">
            {serverErr}. Повторяем подключение.
          </div>
        )}
        {!state ? (
          <p role="status">Подключение к серверу…</p>
        ) : state.needsToken || accountOpen ? (
          <AccountForm
            demo={state.demo}
            required={state.needsToken}
            close={() => setAccountOpen(false)}
            connect={async (token) => {
              await api("login", { refreshToken: token });
              setAccountOpen(false);
              await refresh();
              V((v) => v + 1);
              Z("ИТМО подключён");
            }}
          />
        ) : (
          <>
            <Banner subs={tab === "subs"} building={state.building} />
            <div className="layout">
              <section className="maincol">
                {tab === "schedule" ? (
                  <>
                    <DateStrip day={day} today={today} pick={D} />
                    {!state.demo && (
                      <div className="sport-filter">
                        <label>Вид спорта <select value={sport} onChange={(e) => setSport(e.target.value)}>
                          <option value="all">Все виды спорта</option>
                          {sports.map((type) => <option key={type.id} value={type.id}>{type.value}</option>)}
                        </select></label>
                        {sportsError && <p role="alert">{sportsError} <button className="text-button" onClick={() => V(v => v + 1)}>Повторить</button></p>}
                      </div>
                    )}
                    <div className="lessons-title">
                      <div>
                        <h2>
                          Занятия <small>{loading ? "…" : items.length}</small>
                        </h2>
                      </div>
                      <label className="select">
                        <select
                          aria-label="Фильтр мест"
                          value={filter}
                          onChange={(e) => F(e.target.value)}
                        >
                          <option value="all">Все занятия</option>
                          <option value="free">Есть места</option>
                          <option value="full">Без мест</option>
                        </select>
                        <ChevronDown size={15} />
                      </label>
                    </div>
                    {rowsErr && (
                      <div className="error" role="alert">
                        {rowsErr}{" "}
                        <button
                          className="text-button"
                          onClick={() => V((v) => v + 1)}
                        >
                          Повторить
                        </button>
                      </div>
                    )}
                    {loading ? (
                      <div className="empty">Загружаем расписание…</div>
                    ) : !rowsErr && !items.length ? (
                      <div className="empty">
                        <CalendarDays />
                        <h3>Занятий нет</h3>
                        <p>Выберите другую дату или измените фильтр.</p>
                      </div>
                    ) : (
                      <div className="lesson-list">
                        {items.map((l) => {
                          const sub = watches.find(
                            (w) => w.lesson.day === day && w.lesson.id === l.id,
                          );
                          const past = new Date(l.begins) <= new Date();
                          return (
                            <article
                              className={"lesson " + (past ? "past" : "")}
                              key={l.id}
                            >
                              <div className="lesson-time">
                                <strong>{l.start}</strong>
                                <span>{l.end}</span>
                              </div>
                              <div className="lesson-info">
                                <h3>{l.name}</h3>
                                <p>
                                  <MapPin size={13} />
                                  {l.room || "Аудитория не указана"}
                                </p>
                                {l.signed && <p><Check size={13} /> Вы записаны</p>}
                                {!l.signed && l.available > 0 && !l.canSign && (
                                  <p className="warn">
                                    {l.reasons?.join(" · ") ||
                                      "Есть ограничения на запись"}
                                  </p>
                                )}
                              </div>
                              <span
                                className={
                                  "seat " + (l.available > 0 ? "free" : "")
                                }
                              >
                                <i />
                                {l.available > 0
                                  ? "Мест: " + l.available
                                  : "Нет мест"}
                              </span>
                              <div className="lesson-actions">
                                {sub ? (
                                  <button
                                    className="watched"
                                    onClick={() => T("subs")}
                                  >
                                    <Check size={15} /> В подписках
                                  </button>
                                ) : (
                                  <button
                                    className="subscribe"
                                    disabled={busy || past || !state || !!rowsErr}
                                    onClick={() => setPendingLesson({ lesson: l, sport })}
                                  >
                                    <Plus size={15} />
                                    {past ? "Началось" : "Подписаться"}
                                  </button>
                                )}
                                {l.signed && (
                                  <button className="watched" disabled={busy || past} onClick={() => {
                                    if (window.confirm("Отменить запись на «" + l.name + "» в ИТМО?")) {
                                      act("cancel-booking", { day, sport, lessonId: l.id }, "Запись отменена");
                                    }
                                  }}>Отменить запись</button>
                                )}
                              </div>
                            </article>
                          );
                        })}
                      </div>
                    )}
                  </>
                ) : (
                  <>
                    <div className="subs-title">
                      <h2>
                        Мои занятия <small>{watches.length}</small>
                      </h2>
                    </div>
                    {!watches.length ? (
                      <div className="empty">
                        <Bell size={30} />
                        <h3>Подписок пока нет</h3>
                        <p>
                          Выберите занятие в расписании и нажмите «Следить».
                        </p>
                        <button
                          className="primary"
                          onClick={() => T("schedule")}
                        >
                          Открыть расписание
                        </button>
                      </div>
                    ) : (
                      watches.map((w) => (
                        <WatchCard
                          key={w.id}
                          w={w}
                          checks={state.checks}
                          act={act}
                          busy={busy}
                          demo={state.demo}
                        />
                      ))
                    )}
                  </>
                )}
              </section>
              <aside>
                <section className="monitor-card">
                  <div className="radar">
                    <Radio size={23} />
                  </div>
                  <h2>Мониторинг мест</h2>
                  <p>
                    Следим за выбранными занятиями и сообщаем, когда можно
                    записаться.
                  </p>
                  <div className="stat">
                    <span>
                      <Timer /> Интервал проверки
                    </span>
                    <b>3 сек</b>
                  </div>
                  <div className="stat">
                    <span>
                      <Bell /> Активные подписки
                    </span>
                    <b>{active.length}</b>
                  </div>
                  <div className="stat">
                    <span>
                      <Send /> Telegram
                    </span>
                    <b>{state?.telegram ? "Подключён" : "Не подключён"}</b>
                  </div>
                  {tab === "schedule" && (
                    <button className="aside-button" onClick={() => T("subs")}>
                      {alerts.length
                        ? "Уведомления · " + alerts.length
                        : "Мои подписки"}
                      <ChevronRight size={17} />
                    </button>
                  )}
                </section>
                {alerts.length > 0 && tab === "schedule" && (
                  <div className="alert-box" role="status">
                    <BellRing size={19} />
                    <div>
                      <b>
                        {alerts.some((w) => w.phase === "asking")
                          ? "Успел записаться?"
                          : "Появилось место"}
                      </b>
                      <p>{alerts.map((w) => w.lesson.name).join(", ")}</p>
                      <button className="text-button" onClick={() => T("subs")}>
                        Посмотреть
                      </button>
                    </div>
                  </div>
                )}
                <section className="notify-card">
                  <BellRing size={19} />
                  <div>
                    <h3>Уведомления</h3>
                    <p>
                      {notice === "granted"
                        ? "Уведомления браузера включены."
                        : notice === "denied"
                          ? "Разрешите уведомления в настройках браузера."
                          : "Оповещения на сайте работают, пока открыта вкладка."}
                    </p>
                    {notice === "default" && (
                      <button className="text-button" onClick={enable}>
                        Включить в браузере
                      </button>
                    )}
                  </div>
                </section>
              </aside>
            </div>
          </>
        )}
      </main>
      <footer>
        <span>
          itmonitor <b>/</b> Спорт ИТМО
        </span>
        <span>
          <Clock3 size={14} /> Московское время
        </span>
      </footer>
      {toast && (
        <div role="status" className="toast">
          <Bell size={18} />
          {toast}
          <button aria-label="Закрыть" onClick={() => Z("")}>
            <X size={16} />
          </button>
        </div>
      )}
    </>
  );
}
createRoot(document.getElementById("root")).render(<App />);
