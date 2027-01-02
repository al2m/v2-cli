export type Protocol = 'VLESS' | 'VMess' | 'Trojan' | 'Shadowsocks';

export interface Server {
  key: string;
  subId: string;
  remark: string;
  protocol: Protocol;
  host: string;
  port: number;
  pingMs: number | null; // null = not tested, -1 = timeout
}

export interface Subscription {
  id: string;
  name: string;
  url: string;
  updatedAt: string;
}

export interface ConnectionStatus {
  connected: boolean;
  connecting: boolean;
  serverKey: string | null;
  startedAt: number | null;
  downBps: number;
  upBps: number;
  totalDown: number;
  totalUp: number;
  tunIface: string;
}

export type BypassMode = 'tunnel' | 'direct';

export interface BypassProfile {
  id: string;
  name: string;
  mode: BypassMode;
  apps: string[];
  domains: string[];
  ips: string[];
}

export interface AppTrafficRow {
  name: string;
  downBytes: number;
  upBytes: number;
  connections: number;
}

export interface CoreVersionInfo {
  name: 'xray' | 'sing-box';
  installed: string;
  latest: string;
  hasUpdate: boolean;
  updating?: boolean;
}

export type TunStack = 'system' | 'gvisor' | 'mixed';
export type IPv6Mode = 'disable' | 'prefer_ipv4' | 'enable';
export type DNSResolveMode = 'direct' | 'tunnel';

export interface Settings {
  tunStack: TunStack;
  strictRoute: boolean;
  dnsMode: DNSResolveMode;
  vpnDns: string;
  ipv6Mode: IPv6Mode;
}

export interface AppState {
  mockMode: boolean;
  version: string;
  subscriptions: Subscription[];
  servers: Server[];
  status: ConnectionStatus;
  bypassProfiles: BypassProfile[];
  activeBypassId: string;
  appTraffic: AppTrafficRow[];
  cores: CoreVersionInfo[];
  settings: Settings;
}

export const INITIAL_MOCK_STATE: AppState = {
  mockMode: true,
  version: '1.0.5',
  subscriptions: [
    { id: 'eu', name: 'EU Nodes', url: 'https://example.invalid/sub/eu', updatedAt: '14:20' },
    { id: 'home', name: 'Свой VPS', url: 'vless://personal', updatedAt: '13:05' },
  ],
  servers: [
    { key: 'eu-fi-1', subId: 'eu', remark: 'Финляндия · Хельсинки', protocol: 'VLESS', host: 'fi-hel-01.edge.example', port: 443, pingMs: 38 },
    { key: 'eu-de-1', subId: 'eu', remark: 'Германия · Франкфурт', protocol: 'VLESS', host: 'de-fra-02.edge.example', port: 443, pingMs: 54 },
    { key: 'eu-nl-1', subId: 'eu', remark: 'Нидерланды · Амстердам', protocol: 'VLESS', host: 'nl-ams-01.edge.example', port: 8443, pingMs: 61 },
    { key: 'eu-se-1', subId: 'eu', remark: 'Швеция · Стокгольм', protocol: 'Trojan', host: 'se-sto-03.edge.example', port: 443, pingMs: 49 },
    { key: 'home-pl-1', subId: 'home', remark: 'Польша · Варшава (Reality)', protocol: 'VLESS', host: 'waw.myvps.example', port: 443, pingMs: 67 },
    { key: 'home-jp-1', subId: 'home', remark: 'Япония · Токио', protocol: 'Shadowsocks', host: 'tyo.myvps.example', port: 2443, pingMs: 168 },
    { key: 'eu-tr-1', subId: 'eu', remark: 'Турция · Стамбул', protocol: 'VMess', host: 'tr-ist-01.edge.example', port: 443, pingMs: 112 },
    { key: 'eu-us-1', subId: 'eu', remark: 'США · Нью-Йорк', protocol: 'VLESS', host: 'us-nyc-04.edge.example', port: 443, pingMs: -1 },
  ],
  status: {
    connected: false,
    connecting: false,
    serverKey: 'eu-fi-1',
    startedAt: null,
    downBps: 0,
    upBps: 0,
    totalDown: 0,
    totalUp: 0,
    tunIface: 'singbox_tun',
  },
  bypassProfiles: [
    {
      id: 'default-ru',
      name: 'Россия напрямую',
      mode: 'direct',
      apps: ['aria2c', 'qbittorrent', 'steam'],
      domains: ['domain:ru', 'domain:su', 'domain:xn--p1ai', 'geosite:category-ru'],
      ips: ['geoip:ru', '192.168.0.0/16', '10.0.0.0/8'],
    },
    {
      id: 'dev-only',
      name: 'Только разработка',
      mode: 'tunnel',
      apps: ['code', 'cursor', 'git'],
      domains: ['github.com', 'ghcr.io', 'npmjs.org', 'openai.com'],
      ips: [],
    },
  ],
  activeBypassId: 'default-ru',
  appTraffic: [
    { name: 'firefox', downBytes: 412 * 1024 * 1024, upBytes: 28 * 1024 * 1024, connections: 14 },
    { name: 'telegram-desktop', downBytes: 64 * 1024 * 1024, upBytes: 11 * 1024 * 1024, connections: 4 },
    { name: 'go', downBytes: 18 * 1024 * 1024, upBytes: 2.1 * 1024 * 1024, connections: 2 },
    { name: 'curl', downBytes: 4.4 * 1024 * 1024, upBytes: 340 * 1024, connections: 1 },
  ],
  cores: [
    { name: 'xray', installed: 'v26.2.1', latest: 'v26.2.4', hasUpdate: true },
    { name: 'sing-box', installed: 'v1.14.12', latest: 'v1.14.12', hasUpdate: false },
  ],
  settings: {
    tunStack: 'system',
    strictRoute: true,
    dnsMode: 'tunnel',
    vpnDns: '1.1.1.1',
    ipv6Mode: 'prefer_ipv4',
  },
};

export async function tryFetchBackendState(): Promise<AppState | null> {
  try {
    const ctrl = new AbortController();
    const timer = window.setTimeout(() => ctrl.abort(), 700);
    const res = await fetch('/api/state', { signal: ctrl.signal });
    window.clearTimeout(timer);
    if (!res.ok) return null;
    const data = (await res.json()) as Partial<AppState>;
    if (!data || !Array.isArray(data.servers)) return null;
    return { ...INITIAL_MOCK_STATE, ...data, mockMode: false };
  } catch {
    return null;
  }
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 1024) return `${Math.max(0, Math.round(bytes))} Б`;
  const units = ['КБ', 'МБ', 'ГБ', 'ТБ'];
  let val = bytes / 1024;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx += 1;
  }
  return `${val >= 100 ? Math.round(val) : val.toFixed(1)} ${units[idx]}`;
}

export function formatSpeed(bps: number): string {
  return `${formatBytes(bps)}/с`;
}

export function formatDuration(startedAt: number | null, now: number): string {
  if (!startedAt) return '00:00';
  const totalSec = Math.max(0, Math.floor((now - startedAt) / 1000));
  const h = Math.floor(totalSec / 3600);
  const m = Math.floor((totalSec % 3600) / 60);
  const s = totalSec % 60;
  const pad = (n: number) => String(n).padStart(2, '0');
  return h > 0 ? `${pad(h)}:${pad(m)}:${pad(s)}` : `${pad(m)}:${pad(s)}`;
}
