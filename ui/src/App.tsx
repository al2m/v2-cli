import { useEffect, useRef, useState } from 'react';
import {
  AppState,
  BypassProfile,
  CoreVersionInfo,
  INITIAL_MOCK_STATE,
  Settings,
  formatSpeed,
  tryFetchBackendState,
} from './api';
import { BypassView } from './components/BypassView';
import { ConnectView } from './components/ConnectView';
import {
  IconBypass,
  IconConnect,
  IconSettings,
  IconTraffic,
} from './components/icons';
import { SettingsView } from './components/SettingsView';
import { SpeedSample, TrafficView } from './components/TrafficView';
import { applyAccentTheme, loadSavedAccent } from './theme';

type Tab = 'connect' | 'bypass' | 'traffic' | 'settings';

const NAV_ITEMS: { id: Tab; label: string; icon: () => React.ReactNode }[] = [
  { id: 'connect', label: 'Подключение', icon: IconConnect },
  { id: 'bypass', label: 'Обход', icon: IconBypass },
  { id: 'traffic', label: 'Трафик', icon: IconTraffic },
  { id: 'settings', label: 'Настройки', icon: IconSettings },
];

const INITIAL_HISTORY: SpeedSample[] = Array.from({ length: 32 }, () => ({
  down: 0,
  up: 0,
}));

export function App() {
  const [tab, setTab] = useState<Tab>('connect');
  const [state, setState] = useState<AppState>(INITIAL_MOCK_STATE);
  const [selectedKey, setSelectedKey] = useState<string | null>(
    INITIAL_MOCK_STATE.status.serverKey
  );
  const [accentHex, setAccentHex] = useState<string>(() => loadSavedAccent());
  const [history, setHistory] = useState<SpeedSample[]>(INITIAL_HISTORY);
  const [pinging, setPinging] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  const [toast, setToast] = useState<string | null>(null);
  const toastTimer = useRef<number | null>(null);

  const showToast = (msg: string) => {
    setToast(msg);
    if (toastTimer.current) window.clearTimeout(toastTimer.current);
    toastTimer.current = window.setTimeout(() => setToast(null), 2600);
  };

  useEffect(() => {
    applyAccentTheme(accentHex);
  }, [accentHex]);

  useEffect(() => {
    let active = true;
    tryFetchBackendState().then((remote) => {
      if (!active || !remote) return;
      setState(remote);
      if (remote.status.serverKey) setSelectedKey(remote.status.serverKey);
    });
    return () => {
      active = false;
    };
  }, []);

  useEffect(() => {
    const id = window.setInterval(() => {
      setNow(Date.now());
      setState((prev) => {
        if (!prev.status.connected) return prev;
        const downBps = Math.round(
          (3.2 + Math.sin(Date.now() / 1600) * 1.4 + Math.random() * 2.2) *
            1024 *
            1024
        );
        const upBps = Math.round(
          (0.45 + Math.cos(Date.now() / 2100) * 0.18 + Math.random() * 0.4) *
            1024 *
            1024
        );
        setHistory((h) => [...h.slice(1), { down: downBps, up: upBps }]);
        return {
          ...prev,
          status: {
            ...prev.status,
            downBps,
            upBps,
            totalDown: prev.status.totalDown + downBps,
            totalUp: prev.status.totalUp + upBps,
          },
          appTraffic: prev.appTraffic.map((row, idx) =>
            idx === 0
              ? {
                  ...row,
                  downBytes: row.downBytes + Math.round(downBps * 0.72),
                  upBytes: row.upBytes + Math.round(upBps * 0.65),
                }
              : idx === 1
                ? {
                    ...row,
                    downBytes: row.downBytes + Math.round(downBps * 0.18),
                    upBytes: row.upBytes + Math.round(upBps * 0.2),
                  }
                : row
          ),
        };
      });
    }, 1000);
    return () => window.clearInterval(id);
  }, []);

  const handleAccentChange = (hex: string) => {
    const applied = applyAccentTheme(hex);
    setAccentHex(applied);
  };

  const handleToggleConnect = (targetKey?: string) => {
    const key = targetKey ?? selectedKey ?? state.servers[0]?.key ?? null;
    if (!key) return;

    if (state.status.connected && (!targetKey || targetKey === state.status.serverKey)) {
      setState((prev) => ({
        ...prev,
        status: {
          ...prev.status,
          connected: false,
          connecting: false,
          startedAt: null,
          downBps: 0,
          upBps: 0,
        },
      }));
      setHistory((h) => [...h.slice(1), { down: 0, up: 0 }]);
      showToast('Туннель отключён');
      return;
    }

    setSelectedKey(key);
    setState((prev) => ({
      ...prev,
      status: { ...prev.status, connecting: true, serverKey: key },
    }));

    window.setTimeout(() => {
      const started = Date.now();
      const srv = state.servers.find((s) => s.key === key);
      setState((prev) => ({
        ...prev,
        status: {
          ...prev.status,
          connected: true,
          connecting: false,
          serverKey: key,
          startedAt: started,
          downBps: 2.1 * 1024 * 1024,
          upBps: 310 * 1024,
        },
      }));
      setHistory((h) => [...h.slice(1), { down: 2.1 * 1024 * 1024, up: 310 * 1024 }]);
      showToast(`Подключено: ${srv?.remark ?? key}`);
    }, 450);
  };

  const handlePingAll = () => {
    if (pinging) return;
    setPinging(true);
    window.setTimeout(() => {
      setState((prev) => ({
        ...prev,
        servers: prev.servers.map((s) => {
          if (s.host.includes('nyc')) return { ...s, pingMs: -1 };
          const base = s.pingMs && s.pingMs > 0 ? s.pingMs : 75;
          const jitter = Math.round((Math.random() - 0.5) * 20);
          return { ...s, pingMs: Math.max(22, base + jitter) };
        }),
      }));
      setPinging(false);
      showToast('Пинг обновлён');
    }, 520);
  };

  const handleAddSub = (name: string, url: string) => {
    const id = 'sub-' + Date.now().toString(36);
    const nowTime = new Date().toTimeString().slice(0, 5);
    setState((prev) => ({
      ...prev,
      subscriptions: [...prev.subscriptions, { id, name, url, updatedAt: nowTime }],
      servers: [
        ...prev.servers,
        {
          key: `${id}-1`,
          subId: id,
          remark: `${name} · Auto Node`,
          protocol: url.toLowerCase().startsWith('trojan://') ? 'Trojan' : 'VLESS',
          host: 'node-01.custom.example',
          port: 443,
          pingMs: 62,
        },
      ],
    }));
    showToast(`Подписка «${name}» добавлена`);
  };

  const handleSaveBypass = (updated: BypassProfile) => {
    setState((prev) => ({
      ...prev,
      bypassProfiles: prev.bypassProfiles.map((p) =>
        p.id === updated.id ? updated : p
      ),
    }));
    showToast(`Профиль «${updated.name}» применён`);
  };

  const handleUpdateCore = (name: CoreVersionInfo['name']) => {
    setState((prev) => ({
      ...prev,
      cores: prev.cores.map((c) => (c.name === name ? { ...c, updating: true } : c)),
    }));
    window.setTimeout(() => {
      setState((prev) => ({
        ...prev,
        cores: prev.cores.map((c) =>
          c.name === name
            ? { ...c, installed: c.latest, hasUpdate: false, updating: false }
            : c
        ),
      }));
      showToast(`Ядро ${name} обновлено`);
    }, 700);
  };

  const handleSettingsChange = (next: Settings) => {
    setState((prev) => ({ ...prev, settings: next }));
    showToast('Настройки сохранены');
  };

  return (
    <div className="shell">
      <aside className="rail">
        <div className="brand">
          <span className="brand-mark">
            v2c<span className="accent-dot">.</span>
          </span>
          <span className="brand-ver tabular">v{state.version}</span>
        </div>

        <nav className="nav-list" aria-label="Разделы">
          {NAV_ITEMS.map(({ id, label, icon: Icon }) => (
            <button
              key={id}
              type="button"
              className={`nav-item${tab === id ? ' active' : ''}`}
              onClick={() => setTab(id)}
            >
              <Icon />
              <span>{label}</span>
            </button>
          ))}
        </nav>

        <div className="rail-status">
          <div className="rail-status-row">
            <span
              className={`status-dot${
                state.status.connecting ? ' busy' : state.status.connected ? ' on' : ''
              }`}
            />
            <span>
              {state.status.connecting
                ? 'Подключение…'
                : state.status.connected
                  ? 'Подключён'
                  : 'Отключён'}
            </span>
          </div>
          <div className="rail-speed tabular">
            {state.status.connected
              ? `↓ ${formatSpeed(state.status.downBps)} · ↑ ${formatSpeed(state.status.upBps)}`
              : state.mockMode
                ? 'Демо-режим'
                : state.status.tunIface}
          </div>
        </div>
      </aside>

      <main className="stage">
        <div className="stage-inner">
          {tab === 'connect' && (
            <ConnectView
              subscriptions={state.subscriptions}
              servers={state.servers}
              status={state.status}
              selectedKey={selectedKey}
              now={now}
              pinging={pinging}
              onSelect={setSelectedKey}
              onToggleConnect={handleToggleConnect}
              onPingAll={handlePingAll}
              onAddSub={handleAddSub}
            />
          )}

          {tab === 'bypass' && (
            <BypassView
              profiles={state.bypassProfiles}
              activeId={state.activeBypassId}
              onSelectProfile={(id) =>
                setState((prev) => ({ ...prev, activeBypassId: id }))
              }
              onSaveProfile={handleSaveBypass}
            />
          )}

          {tab === 'traffic' && (
            <TrafficView
              status={state.status}
              history={history}
              appTraffic={state.appTraffic}
            />
          )}

          {tab === 'settings' && (
            <SettingsView
              accentHex={accentHex}
              onAccentChange={handleAccentChange}
              cores={state.cores}
              onUpdateCore={handleUpdateCore}
              settings={state.settings}
              onSettingsChange={handleSettingsChange}
            />
          )}
        </div>
      </main>

      {toast && (
        <div className="toast" role="status" aria-live="polite">
          {toast}
        </div>
      )}
    </div>
  );
}
export default App;
