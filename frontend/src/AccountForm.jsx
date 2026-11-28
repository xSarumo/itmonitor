import React, { useRef, useState } from "react";
import { KeyRound } from "lucide-react";

export default function AccountForm({ demo, required, connect, close }) {
  const input = useRef(null);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState("");
  async function submit(event) {
    event.preventDefault();
    const token = input.current.value.trim();
    if (!token || sending) return;
    input.current.value = "";
    setError("");
    setSending(true);
    try {
      await connect(token);
    } catch (e) {
      setError(e.message);
      input.current?.focus();
    } finally {
      setSending(false);
    }
  }
  return (
    <section className="account-card" aria-labelledby="account-title">
      <div className="radar">
        <KeyRound size={22} />
      </div>
      <h1 id="account-title">
        {required || demo ? "Подключить ИТМО" : "Обновить токен ИТМО"}
      </h1>
      {demo ? (
        <>
          <p>
            Сейчас открыт деморежим. Для входа задайте в файле <code>.env</code>{" "}
            параметры <code>DEMO_MODE=false</code> и <code>WEB_PASSWORD</code>{" "}
            длиной от 12 символов. После перезапуска здесь появится форма входа.
          </p>
          <button className="outline" onClick={close}>
            К расписанию
          </button>
        </>
      ) : (
        <>
          <p>
            Введите свой refresh-токен ИТМО для доступа к расписанию.
            Подключение действует и на сайте, и в вашем Telegram-боте.
          </p>
          <form onSubmit={submit} autoComplete="off">
            <label htmlFor="itmo-token">Refresh-токен ИТМО</label>
            <input
              ref={input}
              id="itmo-token"
              type="password"
              required
              maxLength={32768}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              placeholder="Вставьте токен"
              readOnly={sending}
            />
            {error && (
              <div className="error" role="alert">
                {error}
              </div>
            )}
            <div className="answer">
              <button className="primary" disabled={sending}>
                {sending
                  ? "Проверяем…"
                  : required
                    ? "Подключить"
                    : "Обновить токен"}
              </button>
              {!required && (
                <button
                  type="button"
                  className="outline"
                  disabled={sending}
                  onClick={close}
                >
                  Отмена
                </button>
              )}
            </div>
          </form>
        </>
      )}
    </section>
  );
}
