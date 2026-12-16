import { useId, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { CircleHelp, KeyRound, ListFilter, Radio, ShieldCheck } from "lucide-react";
import { CascadeRulesImport } from "../components/CascadeRulesImport";
import type { AppState } from "../types/app";
import { generatePassword } from "../utils/password";

type Props = {
  state: AppState;
  showSecrets: boolean;
  onChange: (patch: Partial<AppState>) => void;
  onToggleSecrets: () => void;
  onGetJournal: () => void;
  onRegenerateWarpToken: () => Promise<void>;
};

function SettingsHelp({ label, children }: { label: string; children: ReactNode }) {
  const id = useId();
  const [position, setPosition] = useState<{ left: number; top: number } | null>(null);
  function show(target: HTMLElement) {
    const rect = target.getBoundingClientRect();
    const width = Math.min(520, window.innerWidth - 32);
    setPosition({ left: Math.max(16, Math.min(rect.left, window.innerWidth - width - 16)), top: Math.max(16, Math.min(rect.bottom + 8, window.innerHeight - 450)) });
  }
  return <span className="settings-help" tabIndex={0} role="button" aria-label={label} aria-describedby={position ? id : undefined}
    onMouseEnter={(event) => show(event.currentTarget)} onMouseLeave={() => setPosition(null)}
    onFocus={(event) => show(event.currentTarget)} onBlur={() => setPosition(null)}
    onKeyDown={(event) => { if (event.key === "Escape") setPosition(null); }}>
    <CircleHelp size={17} aria-hidden="true" />
    {position && createPortal(<span id={id} className="settings-help-overlay" role="tooltip" style={position}>{children}</span>, document.body)}
  </span>;
}

function ChainDiagram({ cascade = false }: { cascade?: boolean }) {
  return <span className={`chain-diagram ${cascade ? "chain-diagram-cascade" : ""}`} aria-label={cascade ? "Выход с первой ноды по правилам, остальное с последней" : "Выход только с последней ноды"}>
    <span className="chain-block chain-client">Клиент</span><span className="chain-arrow chain-to-first">→</span>
    <span className="chain-block chain-first">Первая<br />нода</span>
    {cascade && <><span className="chain-branch">по правилам ↓</span><span className="chain-block chain-direct">Интернет</span></>}
    <span className="chain-arrow chain-to-last">{cascade && <small>остальное</small>}→</span>
    <span className="chain-block chain-last">Последняя<br />нода</span><span className="chain-arrow chain-to-web">→</span>
    <span className="chain-block chain-web">Интернет</span>
  </span>;
}

export function SettingsTab({
  state,
  showSecrets,
  onChange,
  onToggleSecrets,
  onGetJournal,
  onRegenerateWarpToken,
}: Props) {
  const chainMode = state.chainMode || "udp-relay";
  const [regeneratingWarp, setRegeneratingWarp] = useState(false);

  return (
    <section className="content-page route-settings">
      <div className="settings-grid">
        <div className="table-card settings-card settings-card-wide settings-journal-card">
          <div className="settings-section settings-section-tight">
            <div className="section-icon">
              <Radio size={16} />
            </div>
            <div>
              <b>Журнал сервиса</b>
              <small>
                Записи HopLink с узла маршрута за выбранный период.
              </small>
            </div>
            <button className="btn secondary" onClick={onGetJournal}>
              Получить журнал…
            </button>
          </div>
        </div>

        <div className="table-card settings-card">
          <div className="settings-section">
            <div className="section-icon">
              <Radio size={16} />
            </div>
            <div>
              <b>Сеть и узлы</b>
              <small>Порт, домен входа и поведение серверов на карте.</small>
            </div>
          </div>
          <div className="field-row">
            <label className="field">
              UDP порт
              <input
                className="port-field"
                type="number"
                min="1"
                max="65535"
                value={state.port}
                onChange={(event) =>
                  onChange({ port: Number(event.target.value) })
                }
              />
            </label>
            <label className="field">
              Домен входного узла (необязательно)
              <input
                value={state.entryDomain}
                onChange={(event) =>
                  onChange({ entryDomain: event.target.value })
                }
                placeholder="vpn.example.com"
              />
            </label>
          </div>
          <small className="field-hint settings-inline-hint">
            В ссылку подключения добавляется порт маршрута: {state.port}.
          </small>
          <label className="field">
            Уровень логирования узлов
            <select
              value={state.logLevel || "warn"}
              onChange={(event) =>
                onChange({
                  logLevel: event.target.value as typeof state.logLevel,
                })
              }
            >
              <option value="error">Только ошибки</option>
              <option value="warn">Предупреждения</option>
              <option value="info">Информация</option>
              <option value="debug">Отладка</option>
              <option value="trace">Подробная трассировка</option>
            </select>
            <small className="field-hint">
              Применяется ко всем узлам маршрута при нажатии «Применить».
            </small>
          </label>
          <div className="settings-ping-row">
          <label className="checkbox-field settings-toggle-field">
            <input
              type="checkbox"
              checked={!!state.disableServerPing}
              onChange={(event) =>
                onChange({ disableServerPing: event.target.checked })
              }
            />
            <span>
              Отключить ICMP ping на серверах маршрута при применении
            </span>
          </label>
          <SettingsHelp label="Зачем отключать ping">
            Отключает ответы на ICMP Echo Request. Это затрудняет простые проверки доступности сервера, в том числе со стороны ТСПУ, и может снизить риск блокировки по таким проверкам. Другие способы обнаружения остаются доступны; защита от блокировки не гарантируется.
          </SettingsHelp>
          </div>
          <small className="field-hint">
            На каждом узле цепочки создаётся sysctl-настройка (один раз).
            Снятие сервера с карты или выключение этой опции ответ на ping не
            включает.
          </small>
        </div>

        <div className="table-card settings-card">
          <div className="settings-section">
            <div className="section-icon">
              <Radio size={16} />
            </div>
            <div>
              <b>Hysteria2</b>
              <small>Режим цепочки, маскировка и транспорт между hop.</small>
            </div>
          </div>
          <label className="field">
            <span className="settings-label-help">Режим цепочки
              <SettingsHelp label="Как настроить режим цепочки">
                <b>UDP-реле</b>
                <ChainDiagram />
                <span>Выход только на последней ноде. Добавьте узлы на карту и соедините их по порядку; прямой выход на первой ноде недоступен.</span>
                <b>Каскад HY2</b>
                <ChainDiagram cascade />
                <span>Задайте правила прямого выхода: совпавший трафик выходит с первой ноды, остальной — с последней. Hysteria2 завершается только на первой и последней нодах; промежуточные ноды пересылают пакеты с сохранением маскировки.</span>
              </SettingsHelp>
            </span>
            <select
              value={chainMode}
              onChange={(event) =>
                onChange({ chainMode: event.target.value as AppState["chainMode"] })
              }
            >
              <option value="udp-relay">
                UDP-реле (сквозное шифрование до выхода)
              </option>
              <option value="hy2-cascade">
                Каскад HY2 (маршрутизация на входе, прозрачные хопы)
              </option>
            </select>
            <small className="field-hint">
              В каскадном режиме клиентские ссылки ведут на вход; сертификат и
              пользователи на входном узле.
            </small>
          </label>
          {chainMode === "hy2-cascade" && (
            <div className="field">
              <span className="settings-label-help">
                Транспорт первого перехода
                <SettingsHelp label="Как работает транспорт первого перехода">
                  <b>Подключение без WARP</b>
                  <span className="warp-flow" aria-label="Первый узел соединяется напрямую со вторым">
                    <span>Первый узел</span><i>→</i><span>Второй узел</span>
                  </span>
                  <b>Подключение через WARP</b>
                  <span className="warp-flow" aria-label="Первый узел соединяется со вторым через WARP">
                    <span>Первый узел</span><i>→</i><span className="warp-relay">Cloudflare WARP</span><i>→</i><span>Второй узел</span>
                  </span>
                  <span>С включённым WARP ТСПУ на стороне первого узла видит соединение с сетью Cloudflare, а адрес второго сервера скрыт за туннелем WARP. Через WARP направляется только межсерверный UDP каскада.</span>
                </SettingsHelp>
              </span>
              <div className="settings-ping-row">
                <label className="checkbox-field settings-toggle-field">
                  <input
                    type="checkbox"
                    checked={!!state.cascadeWarpEnabled}
                    onChange={(event) =>
                      onChange({ cascadeWarpEnabled: event.target.checked })
                    }
                  />
                  <span>
                    Первый узел подключается ко второму через Cloudflare WARP
                  </span>
                </label>
              </div>
              <button type="button" className="btn btn-secondary" disabled={regeneratingWarp}
                onClick={async () => {
                  setRegeneratingWarp(true);
                  try { await onRegenerateWarpToken(); } finally { setRegeneratingWarp(false); }
                }}>
                {regeneratingWarp ? "Регистрация Cloudflare…" : "Пересоздать токен Cloudflare"}
              </button>
              <small className="field-hint">При каждом «Применить» с WARP создаётся новый профиль этого маршрута. Кнопка пересоздаёт сохранённый профиль; сервер обновится после «Применить».</small>
            </div>
          )}
          <label className="field">
            SNI
            <input
              value={state.sni}
              onChange={(event) => onChange({ sni: event.target.value })}
              placeholder="Оставьте пустым, чтобы не отправлять"
            />
            <small className="field-hint">
              Пустое значение не попадает в ссылку и не подставляется
              автоматически.
            </small>
          </label>
          <label className="field">
            UDP-маскировка
            <select
              value={state.obfsType || ""}
              onChange={(event) =>
                onChange({
                  obfsType: event.target.value as AppState["obfsType"],
                })
              }
            >
              <option value="">Выключена</option>
              <option value="salamander">Salamander</option>
              <option value="gecko">Gecko (экспериментальная)</option>
            </select>
          </label>
          {!!state.obfsType && (
            <div className="password-row mask-password-row">
              <label className="field">
                Пароль UDP-маскировки
                <input
                  type="password"
                  autoComplete="new-password"
                  value={state.obfsPassword || ""}
                  onChange={(event) =>
                    onChange({ obfsPassword: event.target.value })
                  }
                />
                <small className="field-hint">
                  Тот же пароль у HopLink и у клиента; после смены — снова
                  «Применить».
                </small>
              </label>
              <button
                className="btn secondary generate-password"
                type="button"
                onClick={() => onChange({ obfsPassword: generatePassword(32) })}
              >
                Сгенерировать
              </button>
            </div>
          )}
          {chainMode !== "hy2-cascade" && <label className="field">
            Транспорт между реле
            <select
              value={state.relayTransport || "udp"}
              onChange={(event) =>
                onChange({
                  relayTransport: event.target
                    .value as AppState["relayTransport"],
                })
              }
            >
              <option value="udp">UDP (по умолчанию)</option>
              <option value="ssh">SSH-туннель (мультиплекс UDP)</option>
              <option value="ws">
                WebSocket over TLS (маршрутный сертификат)
              </option>
            </select>
            <small className="field-hint">
              {state.relayTransport === "ws"
                  ? `WSS шифруется TLS-сертификатом маршрута; порт транспорта: ${(state.port || 22033) + 1}.`
                  : state.relayTransport === "ssh"
                    ? `QUIC через SSH; порт транспорта: ${(state.port || 22033) + 1}.`
                    : "Прямой UDP между узлами цепочки."}
            </small>
          </label>}
        </div>

        {chainMode === "hy2-cascade" && (
          <div className="table-card settings-card settings-card-wide settings-rules-card">
            <div className="settings-section">
              <div className="section-icon">
                <ListFilter size={16} />
              </div>
              <div>
                <b>Правила прямого выхода</b>
                <small>
                  Совпавший с правилом трафик с входа выходит напрямую с
                  входного узла; остальной идёт дальше по цепочке.
                </small>
              </div>
            </div>
            <CascadeRulesImport
              domainPatterns={[state.cascadeDomainPatterns, state.cascadeSNIPatterns].filter(Boolean).join("\n")}
              onChange={onChange}
            />
            <div className="settings-rules-fields" style={{ gridTemplateColumns: "1fr" }}>
              <label className="field">
                Домены, SNI и IP (по одному правилу на строку)
                <textarea
                  rows={5}
                  value={[state.cascadeDomainPatterns, state.cascadeSNIPatterns].filter(Boolean).join("\n")}
                  onChange={(event) =>
                    onChange({ cascadeDomainPatterns: event.target.value, cascadeSNIPatterns: "" })
                  }
                  placeholder={"domain:vk.com\nip:1.2.3.4\nip:10.0.0.0/8"}
                />
                <small className="field-hint">
                  Regex, <code>domain:имя</code>, <code>keyword:текст</code>,{" "}
                  <code>full:хост</code>, <code>ip:1.2.3.4</code> или <code>ip:10.0.0.0/8</code>.
                  Проверяется адрес назначения и SNI TLS для TCP. Пустой список — трафик на следующий хоп.
                </small>
              </label>
              <label className="field">
                Ссылки на списки (по одной на строку)
                <textarea
                  rows={4}
                  value={state.cascadeRuleSources ?? ""}
                  onChange={(event) => onChange({ cascadeRuleSources: event.target.value })}
                  placeholder="https://example.com/rules.json"
                  spellCheck={false}
                />
                <small className="field-hint">
                  Входной хоп скачивает списки при запуске и обновляет с выбранным интервалом.
                  Поддерживаются Amnezia JSON, sing-box JSON, geosite.dat (категория category-ru), JSON-массив строк и текстовые списки доменов/IP/CIDR. Повторы удаляются в общем наборе правил.
                  При ошибке используется последняя рабочая копия, повторная попытка — через минуту.
                  Если копии ещё нет, сервис работает без этого источника до успешной загрузки.
                </small>
              </label>
              <label className="field">
                Обновлять списки каждые
                <select
                  value={state.cascadeRefreshHours || 6}
                  onChange={(event) => onChange({ cascadeRefreshHours: Number(event.target.value) })}
                >
                  {[1, 2, 4, 6, 8, 12, 16, 24].map((hours) => (
                    <option key={hours} value={hours}>
                      {hours} {hours === 1 ? "час" : hours < 5 ? "часа" : "часов"}
                    </option>
                  ))}
                </select>
              </label>

            </div>
          </div>
        )}

        <div className="table-card settings-card settings-card-wide">
          <div className="settings-section">
            <div className="section-icon">
              <KeyRound size={16} />
            </div>
            <div>
              <b>Ключи и сертификаты</b>
              <small>
                Секреты маршрута в зашифрованных настройках.
              </small>
            </div>
            <button className="text-btn" onClick={onToggleSecrets}>
              {showSecrets ? "Скрыть" : "Показать"}
            </button>
          </div>
          {showSecrets ? (
            <div className="settings-secrets-grid">
              <label className="field">
                Общий ключ цепочки
                <textarea
                  rows={3}
                  value={state.chainKey}
                  onChange={(event) =>
                    onChange({ chainKey: event.target.value })
                  }
                />
              </label>
              <label className="field">
                TLS сертификат
                <textarea
                  rows={5}
                  value={state.certificate}
                  onChange={(event) =>
                    onChange({ certificate: event.target.value })
                  }
                />
              </label>
              <label className="field">
                TLS приватный ключ
                <textarea
                  rows={5}
                  value={state.certificateKey}
                  onChange={(event) =>
                    onChange({ certificateKey: event.target.value })
                  }
                />
              </label>
            </div>
          ) : (
            <div className="secret-state">
              <ShieldCheck size={18} />
              <span>
                <b>
                  {state.chainKey
                    ? "Ключ цепочки сохранён"
                    : "Ключ будет создан при первом применении"}
                </b>
                <small>
                  {state.certificateLifetime ||
                    (state.certificate
                      ? "TLS-сертификат и приватный ключ сохранены"
                      : "TLS-пара будет создана автоматически")}
                </small>
              </span>
            </div>
          )}
          {showSecrets && !!state.certificateLifetime && (
            <p className="field-hint">{state.certificateLifetime}</p>
          )}
        </div>
      </div>
    </section>
  );
}
