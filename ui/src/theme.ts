export interface AccentPreset {
  id: string;
  label: string;
  hex: string;
}

export const ACCENT_PRESETS: AccentPreset[] = [
  { id: 'orange', label: 'Оранжевый', hex: '#FF6B35' },
  { id: 'emerald', label: 'Изумруд', hex: '#10B981' },
  { id: 'cobalt', label: 'Кобальт', hex: '#38BDF8' },
];

export const DEFAULT_ACCENT = ACCENT_PRESETS[0].hex;
const STORAGE_KEY = 'v2c.accent.hex';

export interface RGB {
  r: number;
  g: number;
  b: number;
}

export function clampByte(n: number): number {
  return Math.max(0, Math.min(255, Math.round(Number.isFinite(n) ? n : 0)));
}

export function normalizeHex(input: string): string | null {
  const clean = input.trim().replace(/^#/, '');
  if (/^[0-9a-fA-F]{3}$/.test(clean)) {
    const expanded = clean
      .split('')
      .map((ch) => ch + ch)
      .join('');
    return '#' + expanded.toUpperCase();
  }
  if (/^[0-9a-fA-F]{6}$/.test(clean)) {
    return '#' + clean.toUpperCase();
  }
  return null;
}

export function hexToRgb(hex: string): RGB {
  const norm = normalizeHex(hex) ?? DEFAULT_ACCENT;
  const n = parseInt(norm.slice(1), 16);
  return {
    r: (n >> 16) & 255,
    g: (n >> 8) & 255,
    b: n & 255,
  };
}

export function rgbToHex({ r, g, b }: RGB): string {
  const toHex = (v: number) => clampByte(v).toString(16).padStart(2, '0');
  return ('#' + toHex(r) + toHex(g) + toHex(b)).toUpperCase();
}

export function rgbToHue({ r, g, b }: RGB): number {
  const rn = r / 255;
  const gn = g / 255;
  const bn = b / 255;
  const max = Math.max(rn, gn, bn);
  const min = Math.min(rn, gn, bn);
  const d = max - min;
  if (d === 0) return 0;
  let h = 0;
  if (max === rn) h = ((gn - bn) / d) % 6;
  else if (max === gn) h = (bn - rn) / d + 2;
  else h = (rn - gn) / d + 4;
  return Math.round((h * 60 + 360) % 360);
}

export function hslToRgb(h: number, s: number, l: number): RGB {
  const hn = ((h % 360) + 360) % 360;
  const c = (1 - Math.abs(2 * l - 1)) * s;
  const x = c * (1 - Math.abs(((hn / 60) % 2) - 1));
  const m = l - c / 2;
  let r = 0;
  let g = 0;
  let b = 0;
  if (hn < 60) [r, g, b] = [c, x, 0];
  else if (hn < 120) [r, g, b] = [x, c, 0];
  else if (hn < 180) [r, g, b] = [0, c, x];
  else if (hn < 240) [r, g, b] = [0, x, c];
  else if (hn < 300) [r, g, b] = [x, 0, c];
  else [r, g, b] = [c, 0, x];
  return {
    r: clampByte((r + m) * 255),
    g: clampByte((g + m) * 255),
    b: clampByte((b + m) * 255),
  };
}

function channelLuminance(c: number): number {
  const s = c / 255;
  return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
}

export function contrastForeground(hex: string): string {
  const { r, g, b } = hexToRgb(hex);
  const L =
    0.2126 * channelLuminance(r) +
    0.7152 * channelLuminance(g) +
    0.0722 * channelLuminance(b);
  // Compare contrast against dark (#0A0B0D, L~0.003) vs white (#FFFFFF, L=1.0)
  const contrastDark = (L + 0.05) / 0.053;
  const contrastLight = 1.05 / (L + 0.05);
  return contrastDark >= contrastLight ? '#0A0B0D' : '#FFFFFF';
}

export function loadSavedAccent(): string {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (raw) {
      const norm = normalizeHex(raw);
      if (norm) return norm;
    }
  } catch {
    // ignore storage failures
  }
  return DEFAULT_ACCENT;
}

export function applyAccentTheme(hex: string): string {
  const norm = normalizeHex(hex) ?? DEFAULT_ACCENT;
  const { r, g, b } = hexToRgb(norm);
  const fg = contrastForeground(norm);
  const root = document.documentElement;
  root.style.setProperty('--accent', norm);
  root.style.setProperty('--accent-rgb', `${r}, ${g}, ${b}`);
  root.style.setProperty('--accent-soft', `rgba(${r}, ${g}, ${b}, 0.12)`);
  root.style.setProperty('--accent-border', `rgba(${r}, ${g}, ${b}, 0.38)`);
  root.style.setProperty('--accent-glow', `rgba(${r}, ${g}, ${b}, 0.22)`);
  root.style.setProperty('--accent-fg', fg);
  try {
    localStorage.setItem(STORAGE_KEY, norm);
  } catch {
    // ignore storage failures
  }
  return norm;
}
