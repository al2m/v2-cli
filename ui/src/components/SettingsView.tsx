import { useEffect, useState } from 'react';
import {
  CoreVersionInfo,
  DNSResolveMode,
  IPv6Mode,
  Settings,
  TunStack,
} from '../api';
import {
  ACCENT_PRESETS,
  hexToRgb,
  hslToRgb,
  normalizeHex,
  rgbToHex,
  rgbToHue,
} from '../theme';
import { IconRefresh } from './icons';

interface SettingsViewProps {
  accentHex: string;
  onAccentChange: (hex: string) => void;
  cores: CoreVersionInfo[];
  onUpdateCore: (name: CoreVersionInfo['name']) => void;
  settings: Settings;
  onSettingsChange: (next: Settings) => void;
}

export function SettingsView({
  accentHex,
  onAccentChange,
  cores,
  onUpdateCore,
  settings,
  onSettingsChange,
}: SettingsViewProps) {
  const rgb = hexToRgb(accentHex);
  const hue = rgbToHue(rgb);
  const [hexDraft, setHexDraft] = useState(accentHex);

  useEffect(() => {
    setHexDraft(accentHex);
  }, [accentHex]);

  const setChannel = (channel: 'r' | 'g' | 'b', val: number) => {
    const next = { ...rgb, [channel]: val };
    onAccentChange(rgbToHex(next));
  };

  const handleHexChange = (raw: string) => {
    setHexDraft(raw);
    const norm = normalizeHex(raw);
    if (norm) onAccentChange(norm);
  };

  return (
    <>
      <div className="view-head">
        <div>
          <h1 className="view-title">Настройки</h1>
          <div className="view-sub">Тема оформления, свежие ядра с GitHub и параметры TUN.</div>
        </div>
      </div>

      <section className="section">
        <div className="section-head">
          <h2 className="section-title">Оформление</h2>
          <span className="section-desc">3 базовых акцента или любой свой цвет в RGB</span>
        </div>

        <div className="theme-presets" role="radiogroup" aria-label="Акцентная тема">
          {ACCENT_PRESETS.map((preset) => {
            const active = accentHex.toUpperCase() === preset.hex.toUpperCase();
            return (
              <button
                key={preset.id}
                type="button"
                role="radio"
                aria-checked={active}
                className={`preset-option${active ? ' active' : ''}`}
                onClick={() => onAccentChange(preset.hex)}
              >
                <span className="swatch" style={{ background: preset.hex }} />
                <span>{preset.label}</span>
                <span className="preset-hex mono">{preset.hex}</span>
              </button>
            );
          })}
        </div>

        <div className="rgb-panel">
          <div className="rgb-top">
            <div className="rgb-preview">
              <div className="rgb-swatch-lg" style={{ background: accentHex }} />
              <div>
                <div className="setting-label">Свой RGB-акцент</div>
                <div className="setting-hint tabular">
                  rgb({rgb.r}, {rgb.g}, {rgb.b})
                </div>
              </div>
            </div>

            <div className="hex-input-wrap">
              <label className="field-hint" htmlFor="accent-hex">
                Hex
              </label>
              <input
                id="accent-hex"
                className="hex-input"
                value={hexDraft}
                maxLength={7}
                onChange={(e) => handleHexChange(e.target.value)}
                onBlur={() => setHexDraft(accentHex)}
                spellCheck={false}
              />
            </div>
          </div>

          <input
            type="range"
            className="hue-track"
            min={0}
            max={359}
            value={hue}
            aria-label="Оттенок"
            onChange={(e) => {
              const nextRgb = hslToRgb(Number(e.target.value), 0.9, 0.6);
              onAccentChange(rgbToHex(nextRgb));
            }}
          />

          <div className="rgb-sliders">
            <div className="rgb-channel">
              <div className="rgb-channel-head tabular">
                <span>R</span>
                <strong>{rgb.r}</strong>
              </div>
              <input
                type="range"
                className="rgb-slider"
                min={0}
                max={255}
                value={rgb.r}
                aria-label="Красный канал"
                style={{
                  background: `linear-gradient(to right, rgb(0, ${rgb.g}, ${rgb.b}), rgb(255, ${rgb.g}, ${rgb.b}))`,
                }}
                onChange={(e) => setChannel('r', Number(e.target.value))}
              />
            </div>

            <div className="rgb-channel">
              <div className="rgb-channel-head tabular">
                <span>G</span>
                <strong>{rgb.g}</strong>
              </div>
              <input
                type="range"
                className="rgb-slider"
                min={0}
                max={255}
                value={rgb.g}
                aria-label="Зелёный канал"
                style={{
                  background: `linear-gradient(to right, rgb(${rgb.r}, 0, ${rgb.b}), rgb(${rgb.r}, 255, ${rgb.b}))`,
                }}
                onChange={(e) => setChannel('g', Number(e.target.value))}
              />
            </div>

            <div className="rgb-channel">
              <div className="rgb-channel-head tabular">
                <span>B</span>
                <strong>{rgb.b}</strong>
              </div>
              <input
                type="range"
                className="rgb-slider"
                min={0}
                max={255}
                value={rgb.b}
                aria-label="Синий канал"
                style={{
                  background: `linear-gradient(to right, rgb(${rgb.r}, ${rgb.g}, 0), rgb(${rgb.r}, ${rgb.g}, 255))`,
                }}
                onChange={(e) => setChannel('b', Number(e.target.value))}
              />
            </div>
          </div>
        </div>
      </section>

      <section className="section">
        <div className="section-head">
          <h2 className="section-title">Ядра</h2>
          <span className="section-desc">Скачиваются напрямую с GitHub без вшитых копий</span>
        </div>

        <div>
          {cores.map((core) => (
            <div className="core-row" key={core.name}>
              <span className="core-name mono">{core.name}</span>
              <span className="core-versions tabular">
                Установлено: <strong>{core.installed}</strong> · Последняя:{' '}
                <strong>{core.latest}</strong>
              </span>
              <button
                type="button"
                className={`btn${core.hasUpdate ? ' btn-primary' : ''}`}
                disabled={Boolean(core.updating) || !core.hasUpdate}
                onClick={() => onUpdateCore(core.name)}
              >
                <IconRefresh />
                <span>
                  {core.updating
                    ? 'Обновление…'
                    : core.hasUpdate
                      ? 'Обновить'
                      : 'Актуально'}
                </span>
              </button>
            </div>
          ))}
        </div>
      </section>

      <section className="section">
        <div className="section-head">
          <h2 className="section-title">Сеть и TUN</h2>
        </div>

        <div>
          <div className="setting-row">
            <div>
              <div className="setting-label">TUN Stack</div>
              <div className="setting-hint">Стек обработки пакетов в sing-box</div>
            </div>
            <div className="segmented" role="radiogroup" aria-label="TUN Stack">
              {(['system', 'gvisor', 'mixed'] as TunStack[]).map((st) => (
                <button
                  key={st}
                  type="button"
                  role="radio"
                  aria-checked={settings.tunStack === st}
                  className={`seg-btn${settings.tunStack === st ? ' active' : ''}`}
                  onClick={() => onSettingsChange({ ...settings, tunStack: st })}
                >
                  {st}
                </button>
              ))}
            </div>
          </div>

          <div className="setting-row">
            <div>
              <div className="setting-label">Strict Route</div>
              <div className="setting-hint">Жёсткий перехват утечек вне TUN</div>
            </div>
            <button
              type="button"
              role="switch"
              aria-checked={settings.strictRoute}
              className={`switch${settings.strictRoute ? ' on' : ''}`}
              onClick={() =>
                onSettingsChange({ ...settings, strictRoute: !settings.strictRoute })
              }
            >
              <span className="switch-knob" />
            </button>
          </div>

          <div className="setting-row">
            <div>
              <div className="setting-label">DNS</div>
              <div className="setting-hint">Маршрут резолва для проксируемых доменов</div>
            </div>
            <div className="segmented" role="radiogroup" aria-label="Режим DNS">
              {([
                ['tunnel', 'Через туннель'],
                ['direct', 'Напрямую'],
              ] as [DNSResolveMode, string][]).map(([val, label]) => (
                <button
                  key={val}
                  type="button"
                  role="radio"
                  aria-checked={settings.dnsMode === val}
                  className={`seg-btn${settings.dnsMode === val ? ' active' : ''}`}
                  onClick={() => onSettingsChange({ ...settings, dnsMode: val })}
                >
                  {label}
                </button>
              ))}
            </div>
          </div>

          <div className="setting-row">
            <div>
              <div className="setting-label">IPv6</div>
              <div className="setting-hint">Поведение IPv6 внутри TUN-интерфейса</div>
            </div>
            <div className="segmented" role="radiogroup" aria-label="Режим IPv6">
              {([
                ['disable', 'Выкл'],
                ['prefer_ipv4', 'IPv4'],
                ['enable', 'Вкл'],
              ] as [IPv6Mode, string][]).map(([val, label]) => (
                <button
                  key={val}
                  type="button"
                  role="radio"
                  aria-checked={settings.ipv6Mode === val}
                  className={`seg-btn${settings.ipv6Mode === val ? ' active' : ''}`}
                  onClick={() => onSettingsChange({ ...settings, ipv6Mode: val })}
                >
                  {label}
                </button>
              ))}
            </div>
          </div>
        </div>
      </section>
    </>
  );
}
