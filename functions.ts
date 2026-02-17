// Exported functions become SQLite functions automatically.
// Objects with {init, step, done} become aggregate functions.
// Group volatile functions inside: export const nondeterministic = { ... }

type SqlValue = string | number | boolean | null;

interface Aggregate<T> {
  init: T;
  deterministic?: boolean;
  step: (acc: T, ...args: SqlValue[]) => T;
  done: (acc: T) => SqlValue;
}

// ── String ──────────────────────────────────────────────────────────────────

export function upper(s: SqlValue): string | null {
  if (s == null) return null;
  return String(s).toUpperCase();
}

export function reverse(s: SqlValue): string | null {
  if (s == null) return null;
  return String(s).split("").reverse().join("");
}

export function slugify(s: SqlValue): string | null {
  if (s == null) return null;
  return String(s)
    .toLowerCase()
    .trim()
    .replace(/[^\w\s-]/g, "")
    .replace(/[\s_-]+/g, "-")
    .replace(/^-+|-+$/g, "");
}

// ── Math ────────────────────────────────────────────────────────────────────

export function tax(amount: SqlValue, rate: SqlValue): number | null {
  if (amount == null) return null;
  return Number(amount) * (1 + Number(rate || 0));
}

export function discount(price: SqlValue, pct: SqlValue): number | null {
  if (price == null) return null;
  return Number(price) * (1 - Number(pct || 0) / 100);
}

export function format_currency(n: SqlValue): string | null {
  if (n == null) return null;
  return "$" + Number(n).toFixed(2);
}

// ── Validation ──────────────────────────────────────────────────────────────

export function validate_email(email: SqlValue): boolean {
  if (email == null) return false;
  return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(String(email));
}

export function parse_json(str: SqlValue, path?: SqlValue): string | null {
  if (str == null) return null;
  try {
    const obj = JSON.parse(String(str));
    if (path == null) return JSON.stringify(obj);
    const parts = String(path).split(".");
    let val: unknown = obj;
    for (const part of parts) {
      val = (val as Record<string, unknown>)[part];
      if (val === undefined) return null;
    }
    return typeof val === "object" ? JSON.stringify(val) : String(val);
  } catch {
    return null;
  }
}

// ── Dates ───────────────────────────────────────────────────────────────────

export function date_format(ts: SqlValue, fmt?: SqlValue): string | null {
  if (ts == null) return null;
  const d = new Date(String(ts));
  if (isNaN(d.getTime())) return null;
  const p = (n: number) => String(n).padStart(2, "0");
  return (String(fmt) || "YYYY-MM-DD")
    .replace("YYYY", String(d.getFullYear()))
    .replace("MM", p(d.getMonth() + 1))
    .replace("DD", p(d.getDate()))
    .replace("HH", p(d.getHours()))
    .replace("mm", p(d.getMinutes()))
    .replace("ss", p(d.getSeconds()));
}

export function days_between(a: SqlValue, b: SqlValue): number | null {
  if (a == null || b == null) return null;
  const d1 = new Date(String(a));
  const d2 = new Date(String(b));
  if (isNaN(d1.getTime()) || isNaN(d2.getTime())) return null;
  return Math.floor(Math.abs(d2.getTime() - d1.getTime()) / 86400000);
}

// ── Non-Deterministic ───────────────────────────────────────────────────────
// Group volatile functions here — the Go bridge registers each as non-deterministic.

export function random(): number {
  return Math.random();
}

export function now(): string {
  return new Date().toISOString();
}

export function uuid(): string {
  return "xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx".replace(/[xy]/g, (c) => {
    const r = (Math.random() * 16) | 0;
    return (c === "x" ? r : (r & 3) | 8).toString(16);
  });
}

export const nondeterministic = { random, now, uuid };

// ── Aggregates ──────────────────────────────────────────────────────────────

export const concat_agg: Aggregate<string> = {
  init: "",
  step(acc, v) {
    if (v == null) return acc;
    return acc === "" ? String(v) : acc + ", " + String(v);
  },
  done(acc) {
    return acc;
  },
};

export const sum_squares: Aggregate<number> = {
  init: 0,
  step(acc, v) {
    if (v == null) return acc;
    const n = Number(v);
    return acc + n * n;
  },
  done(acc) {
    return acc;
  },
};

interface AvgState {
  sum: number;
  count: number;
}

export const mean: Aggregate<AvgState> = {
  init: { sum: 0, count: 0 },
  step(acc, v) {
    if (v == null) return acc;
    return { sum: acc.sum + Number(v), count: acc.count + 1 };
  },
  done(acc) {
    return acc.count === 0 ? null : acc.sum / acc.count;
  },
};
