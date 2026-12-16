import { useEffect, useState } from "react";
import { Download, RefreshCw, Settings2 } from "lucide-react";
import * as AppApi from "../../wailsjs/go/desktop/App";

type Update = {
  installed: string;
  latest: string;
  available: boolean;
  url: string;
  digest: string;
};

export function DesktopSettingsTab({
  installSource,
  onInstallSourceChange,
  serverVersion,
  onServerVersionChange,
}: {
  installSource: "source" | "github";
  onInstallSourceChange: (source: "source" | "github") => Promise<void>;
  serverVersion: string;
  onServerVersionChange: (version: string) => Promise<void>;
}) {
  const [update, setUpdate] = useState<Update | null>(null);
  const [installed, setInstalled] = useState("…");
  const [checking, setChecking] = useState(false);
  const [updating, setUpdating] = useState(false);
  const [saving, setSaving] = useState(false);
  const [message, setMessage] = useState("");
  const [versions, setVersions] = useState<string[]>([]);
  const [loadingVersions, setLoadingVersions] = useState(false);

  const check = async () => {
    setChecking(true);
    setMessage("");
    try {
      setUpdate(await AppApi.CheckDesktopUpdate());
    } catch (error) {
      setMessage(`Не удалось проверить обновления: ${String(error)}`);
    } finally {
      setChecking(false);
    }
  };
  useEffect(() => {
    void AppApi.GetDesktopVersion().then(setInstalled);
    void check();
    setLoadingVersions(true);
    void AppApi.GetServerVersions().then(setVersions).catch((error: unknown) => {
      setMessage(`Не удалось загрузить версии серверного HopLink: ${String(error)}`);
    }).finally(() => setLoadingVersions(false));
  }, []);

  const saveSource = async (source: "source" | "github") => {
    setSaving(true);
    setMessage("");
    try {
      await onInstallSourceChange(source);
    } catch (error) {
      setMessage(`Не удалось сохранить настройку: ${String(error)}`);
    } finally {
      setSaving(false);
    }
  };

  const updateDesktop = async () => {
    setUpdating(true);
    setMessage("Скачиваю и подготавливаю обновление…");
    try {
      await AppApi.InstallDesktopUpdate();
      setMessage(
        "Обновление установлено. HopLink перезапустится автоматически.",
      );
    } catch (error) {
      setMessage(`Не удалось установить обновление: ${String(error)}`);
      setUpdating(false);
    }
  };

  return (
    <section className="content-page desktop-settings">
      <div className="page-head">
        <div>
          <h1>
            <Settings2 size={21} /> Настройки приложения
          </h1>
          <p>Версии и способ установки HopLink на серверы</p>
        </div>
      </div>
      <div className="desktop-settings-card">
        <h2>Обновление desktop</h2>
        <div className="desktop-version-grid">
          <div>
            <span>Установленная версия</span>
            <strong>{update?.installed || installed}</strong>
          </div>
          <div>
            <span>Последняя версия</span>
            <strong>
              {update?.latest || (checking ? "Проверка…" : "Недоступна")}
            </strong>
          </div>
        </div>
        <div className="desktop-settings-actions">
          <button
            className="btn"
            onClick={() => void check()}
            disabled={checking}
          >
            <RefreshCw size={14} /> Проверить
          </button>
          <button
            className="btn primary"
            onClick={() => void updateDesktop()}
            disabled={!update?.available || checking || updating}
          >
            <Download size={14} /> {updating ? "Обновление…" : "Обновить"}
          </button>
        </div>
        <p>
          Приложение скачает и проверит обновление, затем закроется, заменит
          свою программу и запустится снова. Настройки будут сохранены.
        </p>
      </div>
      <div className="desktop-settings-card">
        <h2>Установка HopLink на сервер</h2>
        <p>Выбранный способ используется при следующем применении маршрута.</p>
        <label className="desktop-install-option">
          <input
            type="radio"
            name="install-source"
            checked={installSource === "source"}
            disabled={saving}
            onChange={() => void saveSource("source")}
          />
          <span>
            <strong>Собрать из исходников</strong>
            <small>
              Собирает Linux-бинарник локально. Нужны исходники проекта и Go в
              PATH.
            </small>
          </span>
        </label>
        <label className="desktop-install-option">
          <input
            type="radio"
            name="install-source"
            checked={installSource === "github"}
            disabled={saving}
            onChange={() => void saveSource("github")}
          />
          <span>
            <strong>Скачать релиз с GitHub</strong>
            <small>
              Скачивает готовый Linux-бинарник для архитектуры сервера перед
              применением.
            </small>
          </span>
        </label>
        {installSource === "github" && (
          <label className="field desktop-server-version-field">
            Версия образа HopLink
            <select
              value={serverVersion || "latest"}
              disabled={saving || loadingVersions}
              onChange={(event) => {
                setSaving(true);
                setMessage("");
                void onServerVersionChange(event.target.value).catch((error) => {
                  setMessage(`Не удалось сохранить версию: ${String(error)}`);
                }).finally(() => setSaving(false));
              }}
            >
              <option value="latest">Последняя версия</option>
              {versions.map((version) => (
                <option key={version} value={version}>
                  v{version}
                </option>
              ))}
            </select>
          </label>
        )}
      </div>
      {message && <p className="desktop-settings-message">{message}</p>}
    </section>
  );
}
