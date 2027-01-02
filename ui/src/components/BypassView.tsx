import { useEffect, useState } from 'react';
import { BypassMode, BypassProfile } from '../api';

interface BypassViewProps {
  profiles: BypassProfile[];
  activeId: string;
  onSelectProfile: (id: string) => void;
  onSaveProfile: (profile: BypassProfile) => void;
}

function splitLines(raw: string): string[] {
  return raw
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean);
}

export function BypassView({
  profiles,
  activeId,
  onSelectProfile,
  onSaveProfile,
}: BypassViewProps) {
  const current = profiles.find((p) => p.id === activeId) ?? profiles[0];
  const [mode, setMode] = useState<BypassMode>(current?.mode ?? 'direct');
  const [appsText, setAppsText] = useState(current?.apps.join('\n') ?? '');
  const [domainsText, setDomainsText] = useState(current?.domains.join('\n') ?? '');
  const [ipsText, setIpsText] = useState(current?.ips.join('\n') ?? '');

  useEffect(() => {
    if (!current) return;
    setMode(current.mode);
    setAppsText(current.apps.join('\n'));
    setDomainsText(current.domains.join('\n'));
    setIpsText(current.ips.join('\n'));
  }, [current]);

  if (!current) {
    return <div className="empty-state">Нет профилей обхода.</div>;
  }

  const handleSave = () => {
    onSaveProfile({
      ...current,
      mode,
      apps: splitLines(appsText),
      domains: splitLines(domainsText),
      ips: splitLines(ipsText),
    });
  };

  return (
    <>
      <div className="view-head">
        <div>
          <h1 className="view-title">Обход</h1>
          <div className="view-sub">
            {mode === 'direct'
              ? 'Список идёт напрямую без VPN, остальной трафик — через туннель.'
              : 'Через VPN идёт только список, остальной трафик — напрямую.'}
          </div>
        </div>
        <button type="button" className="btn btn-primary" onClick={handleSave}>
          Сохранить и применить
        </button>
      </div>

      <div className="toolbar">
        <div className="toolbar-left">
          <div className="segmented" role="tablist" aria-label="Профиль обхода">
            {profiles.map((p) => (
              <button
                key={p.id}
                type="button"
                role="tab"
                aria-selected={p.id === current.id}
                className={`seg-btn${p.id === current.id ? ' active' : ''}`}
                onClick={() => onSelectProfile(p.id)}
              >
                {p.name}
              </button>
            ))}
          </div>
        </div>

        <div className="toolbar-right">
          <div className="segmented" role="radiogroup" aria-label="Режим обхода">
            <button
              type="button"
              role="radio"
              aria-checked={mode === 'direct'}
              className={`seg-btn${mode === 'direct' ? ' active' : ''}`}
              onClick={() => setMode('direct')}
            >
              Напрямую
            </button>
            <button
              type="button"
              role="radio"
              aria-checked={mode === 'tunnel'}
              className={`seg-btn${mode === 'tunnel' ? ' active' : ''}`}
              onClick={() => setMode('tunnel')}
            >
              Через VPN
            </button>
          </div>
        </div>
      </div>

      <div className="editor-grid">
        <div className="field-block">
          <label className="field-label" htmlFor="bypass-apps">
            Приложения
          </label>
          <span className="field-hint">Имя процесса или полный путь, по строке</span>
          <textarea
            id="bypass-apps"
            className="rule-textarea"
            spellCheck={false}
            value={appsText}
            onChange={(e) => setAppsText(e.target.value)}
            placeholder={'aria2c\n/usr/bin/steam\nC:\\Games\\app.exe'}
          />
        </div>

        <div className="field-block">
          <label className="field-label" htmlFor="bypass-domains">
            Домены
          </label>
          <span className="field-hint">domain:, geosite: или точный хост</span>
          <textarea
            id="bypass-domains"
            className="rule-textarea"
            spellCheck={false}
            value={domainsText}
            onChange={(e) => setDomainsText(e.target.value)}
            placeholder={'domain:ru\ngeosite:category-ru'}
          />
        </div>

        <div className="field-block">
          <label className="field-label" htmlFor="bypass-ips">
            IP / CIDR
          </label>
          <span className="field-hint">geoip: или подсеть CIDR</span>
          <textarea
            id="bypass-ips"
            className="rule-textarea"
            spellCheck={false}
            value={ipsText}
            onChange={(e) => setIpsText(e.target.value)}
            placeholder={'geoip:ru\n192.168.0.0/16'}
          />
        </div>
      </div>
    </>
  );
}
