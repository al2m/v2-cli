import { AppTrafficRow, ConnectionStatus, formatBytes, formatSpeed } from '../api';

export interface SpeedSample {
  down: number;
  up: number;
}

interface TrafficViewProps {
  status: ConnectionStatus;
  history: SpeedSample[];
  appTraffic: AppTrafficRow[];
}

function buildPath(values: number[], maxVal: number, width: number, height: number): string {
  if (values.length === 0) return '';
  const padY = 10;
  const usableH = height - padY * 2;
  const stepX = values.length > 1 ? width / (values.length - 1) : width;
  return values
    .map((v, i) => {
      const x = i * stepX;
      const y = height - padY - (Math.max(0, v) / maxVal) * usableH;
      return `${i === 0 ? 'M' : 'L'}${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(' ');
}

function buildArea(values: number[], maxVal: number, width: number, height: number): string {
  if (values.length < 2) return '';
  const line = buildPath(values, maxVal, width, height);
  return `${line} L${width.toFixed(1)},${height.toFixed(1)} L0,${height.toFixed(1)} Z`;
}

export function TrafficView({ status, history, appTraffic }: TrafficViewProps) {
  const width = 640;
  const height = 160;
  const downs = history.map((s) => s.down);
  const ups = history.map((s) => s.up);
  const maxVal = Math.max(256 * 1024, ...downs, ...ups) * 1.15;

  const downLine = buildPath(downs, maxVal, width, height);
  const downArea = buildArea(downs, maxVal, width, height);
  const upLine = buildPath(ups, maxVal, width, height);

  return (
    <>
      <div className="view-head">
        <div>
          <h1 className="view-title">Трафик</h1>
          <div className="view-sub">
            {status.connected
              ? `Активная сессия через ${status.tunIface}`
              : 'Подключитесь, чтобы отслеживать скорость в реальном времени.'}
          </div>
        </div>
      </div>

      <div className="metrics-strip tabular">
        <div className="metric-cell">
          <span className="metric-label">Загрузка сейчас</span>
          <span className="metric-value down">{formatSpeed(status.downBps)}</span>
        </div>
        <div className="metric-cell">
          <span className="metric-label">Отдача сейчас</span>
          <span className="metric-value up">{formatSpeed(status.upBps)}</span>
        </div>
        <div className="metric-cell">
          <span className="metric-label">Получено за сессию</span>
          <span className="metric-value">{formatBytes(status.totalDown)}</span>
        </div>
        <div className="metric-cell">
          <span className="metric-label">Отправлено за сессию</span>
          <span className="metric-value">{formatBytes(status.totalUp)}</span>
        </div>
      </div>

      <div className="chart-panel">
        <div className="chart-head">
          <span className="tabular">Пик шкалы: {formatSpeed(maxVal)}</span>
          <div className="chart-legend">
            <span className="legend-item">
              <span className="legend-line" style={{ background: 'var(--accent)' }} />
              Загрузка
            </span>
            <span className="legend-item">
              <span className="legend-line" style={{ background: 'var(--ok)' }} />
              Отдача
            </span>
          </div>
        </div>

        <svg
          className="chart-svg"
          viewBox={`0 0 ${width} ${height}`}
          preserveAspectRatio="none"
          role="img"
          aria-label="График скорости загрузки и отдачи"
        >
          <defs>
            <linearGradient id="downFill" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="var(--accent)" stopOpacity="0.24" />
              <stop offset="100%" stopColor="var(--accent)" stopOpacity="0" />
            </linearGradient>
          </defs>
          <line x1="0" y1={height * 0.25} x2={width} y2={height * 0.25} stroke="rgba(255,255,255,0.06)" />
          <line x1="0" y1={height * 0.5} x2={width} y2={height * 0.5} stroke="rgba(255,255,255,0.06)" />
          <line x1="0" y1={height * 0.75} x2={width} y2={height * 0.75} stroke="rgba(255,255,255,0.06)" />
          {downArea && <path d={downArea} fill="url(#downFill)" />}
          {downLine && (
            <path d={downLine} fill="none" stroke="var(--accent)" strokeWidth="2.2" strokeLinejoin="round" />
          )}
          {upLine && (
            <path d={upLine} fill="none" stroke="var(--ok)" strokeWidth="1.8" strokeLinejoin="round" opacity="0.9" />
          )}
        </svg>
      </div>

      <div>
        <div className="app-head">
          <span>Приложение</span>
          <span>Загрузка</span>
          <span>Отдача</span>
          <span>Соединения</span>
        </div>
        {appTraffic.map((row) => (
          <div className="app-row tabular" key={row.name}>
            <span className="app-row-name">{row.name}</span>
            <span>{formatBytes(row.downBytes)}</span>
            <span>{formatBytes(row.upBytes)}</span>
            <span style={{ color: 'var(--muted)' }}>{row.connections}</span>
          </div>
        ))}
      </div>
    </>
  );
}
