import { useMemo, useState } from 'react';
import {
  ConnectionStatus,
  Server,
  Subscription,
  formatDuration,
  formatSpeed,
} from '../api';
import { IconPing, IconPlus, IconPower } from './icons';

interface ConnectViewProps {
  subscriptions: Subscription[];
  servers: Server[];
  status: ConnectionStatus;
  selectedKey: string | null;
  now: number;
  pinging: boolean;
  onSelect: (key: string) => void;
  onToggleConnect: (targetKey?: string) => void;
  onPingAll: () => void;
  onAddSub: (name: string, url: string) => void;
}

function pingLabel(ms: number | null): string {
  if (ms === null) return '—';
  if (ms < 0) return 'Таймаут';
  return `${ms} мс`;
}

function pingClass(ms: number | null): string {
  if (ms === null) return 'ping-muted';
  if (ms < 0) return 'ping-bad';
  if (ms < 80) return 'ping-good';
  if (ms < 180) return 'ping-mid';
  return 'ping-bad';
}

export function ConnectView({
  subscriptions,
  servers,
  status,
  selectedKey,
  now,
  pinging,
  onSelect,
  onToggleConnect,
  onPingAll,
  onAddSub,
}: ConnectViewProps) {
  const [subFilter, setSubFilter] = useState<string>('all');
  const [query, setQuery] = useState('');
  const [subModalOpen, setSubModalOpen] = useState(false);
  const [subName, setSubName] = useState('');
  const [subUrl, setSubUrl] = useState('');

  const activeServer = useMemo(() => {
    const key = status.connected ? status.serverKey : selectedKey ?? status.serverKey;
    return servers.find((s) => s.key === key) ?? servers[0] ?? null;
  }, [servers, selectedKey, status.connected, status.serverKey]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return servers.filter((s) => {
      if (subFilter !== 'all' && s.subId !== subFilter) return false;
      if (
        q &&
        !s.remark.toLowerCase().includes(q) &&
        !s.host.toLowerCase().includes(q) &&
        !s.protocol.toLowerCase().includes(q)
      ) {
        return false;
      }
      return true;
    });
  }, [servers, subFilter, query]);

  const handleSubmitSub = (e: React.FormEvent) => {
    e.preventDefault();
    const url = subUrl.trim();
    if (!url) return;
    onAddSub(subName.trim() || 'Новая подписка', url);
    setSubName('');
    setSubUrl('');
    setSubModalOpen(false);
  };

  return (
    <>
      <section className={`connect-strip${status.connected ? ' connected' : ''}`}>
        <div className="connect-info">
          <h1 className="connect-server-name">
            {activeServer ? activeServer.remark : 'Нет серверов'}
          </h1>
          <div className="connect-meta tabular">
            {activeServer && (
              <span>
                {activeServer.protocol} · {activeServer.host}:{activeServer.port}
              </span>
            )}
            {status.connected ? (
              <>
                <span className="down-val">↓ {formatSpeed(status.downBps)}</span>
                <span className="up-val">↑ {formatSpeed(status.upBps)}</span>
                <span>{status.tunIface}</span>
                <span>{formatDuration(status.startedAt, now)}</span>
              </>
            ) : (
              <>
                <span>Отключён</span>
                {activeServer && activeServer.pingMs !== null && (
                  <span className={pingClass(activeServer.pingMs)}>
                    {pingLabel(activeServer.pingMs)}
                  </span>
                )}
              </>
            )}
          </div>
        </div>

        <button
          type="button"
          className={`power-btn${status.connected ? ' connected' : ''}`}
          disabled={status.connecting || !activeServer}
          onClick={() => onToggleConnect(activeServer?.key)}
        >
          <IconPower />
          <span>
            {status.connecting
              ? 'Подключение…'
              : status.connected
                ? 'Отключить'
                : 'Подключить'}
          </span>
        </button>
      </section>

      <div className="toolbar">
        <div className="toolbar-left">
          <div className="segmented" role="tablist" aria-label="Подписки">
            <button
              type="button"
              role="tab"
              aria-selected={subFilter === 'all'}
              className={`seg-btn${subFilter === 'all' ? ' active' : ''}`}
              onClick={() => setSubFilter('all')}
            >
              Все
            </button>
            {subscriptions.map((sub) => (
              <button
                key={sub.id}
                type="button"
                role="tab"
                aria-selected={subFilter === sub.id}
                className={`seg-btn${subFilter === sub.id ? ' active' : ''}`}
                onClick={() => setSubFilter(sub.id)}
              >
                {sub.name}
              </button>
            ))}
          </div>

          <button type="button" className="btn" onClick={() => setSubModalOpen(true)}>
            <IconPlus />
            <span>Подписка</span>
          </button>
        </div>

        <div className="toolbar-right">
          <button
            type="button"
            className="btn"
            disabled={pinging || servers.length === 0}
            onClick={onPingAll}
          >
            <IconPing />
            <span>{pinging ? 'Проверка…' : 'Пинг'}</span>
          </button>

          <input
            type="search"
            className="search-input"
            placeholder="Поиск сервера…"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
        </div>
      </div>

      <div className="table-wrap">
        <div className="server-head">
          <span>Сервер</span>
          <span>Протокол</span>
          <span className="col-host">Адрес</span>
          <span className="col-ping">Пинг</span>
        </div>

        <div className="server-list" role="listbox" aria-label="Список серверов">
          {filtered.length === 0 ? (
            <div className="empty-state">Ничего не найдено. Попробуйте другой фильтр.</div>
          ) : (
            filtered.map((srv) => {
              const isSelected = srv.key === selectedKey;
              const isLive = status.connected && status.serverKey === srv.key;
              return (
                <button
                  key={srv.key}
                  type="button"
                  role="option"
                  aria-selected={isSelected}
                  className={`server-row${isSelected ? ' selected' : ''}`}
                  onClick={() => onSelect(srv.key)}
                  onDoubleClick={() => onToggleConnect(srv.key)}
                >
                  <span className="col-name">
                    {isLive && <span className="active-ring" aria-label="Подключено" />}
                    <span>{srv.remark}</span>
                  </span>
                  <span className="col-proto">{srv.protocol}</span>
                  <span className="col-host tabular">
                    {srv.host}:{srv.port}
                  </span>
                  <span className={`col-ping tabular ${pingClass(srv.pingMs)}`}>
                    {pingLabel(srv.pingMs)}
                  </span>
                </button>
              );
            })
          )}
        </div>
      </div>

      {subModalOpen && (
        <div
          className="modal-backdrop"
          onClick={() => setSubModalOpen(false)}
          role="presentation"
        >
          <form
            className="modal"
            onClick={(e) => e.stopPropagation()}
            onSubmit={handleSubmitSub}
          >
            <h3>Добавить подписку</h3>
            <div className="field-block">
              <label className="field-hint" htmlFor="sub-name">
                Название
              </label>
              <input
                id="sub-name"
                className="modal-input"
                placeholder="Например, Основная"
                value={subName}
                onChange={(e) => setSubName(e.target.value)}
              />
            </div>
            <div className="field-block">
              <label className="field-hint" htmlFor="sub-url">
                Ссылка подписки или URI (vless://, trojan://, ss://)
              </label>
              <input
                id="sub-url"
                className="modal-input mono"
                placeholder="https://… или vless://…"
                value={subUrl}
                onChange={(e) => setSubUrl(e.target.value)}
                required
                autoFocus
              />
            </div>
            <div className="modal-actions">
              <button type="button" className="btn" onClick={() => setSubModalOpen(false)}>
                Отмена
              </button>
              <button type="submit" className="btn btn-primary">
                Добавить
              </button>
            </div>
          </form>
        </div>
      )}
    </>
  );
}
