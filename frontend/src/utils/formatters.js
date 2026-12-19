/**
 * Formatadores de exibição. Valores ausentes viram "—" em vez de números inventados.
 * A API serializa decimais (shopspring/decimal) como string, por isso a conversão com Number().
 */
export function toNumber(value) {
  if (value === null || value === undefined || value === '') return null;
  const n = Number(value);
  return Number.isFinite(n) ? n : null;
}

export function formatCurrency(value) {
  const n = toNumber(value);
  if (n === null) return '—';
  return new Intl.NumberFormat('pt-BR', { style: 'currency', currency: 'BRL' }).format(n);
}

export function formatDate(value) {
  if (!value) return '—';
  const d = new Date(value);
  if (Number.isNaN(d.getTime()) || d.getUTCFullYear() <= 1) return '—';
  return d.toLocaleDateString('pt-BR', { timeZone: 'UTC' });
}

export function formatDateTime(value) {
  if (!value) return '—';
  const d = new Date(value);
  if (Number.isNaN(d.getTime()) || d.getUTCFullYear() <= 1) return '—';
  return d.toLocaleString('pt-BR');
}

export function sumBy(items, key) {
  return items.reduce((acc, item) => acc + (toNumber(item[key]) || 0), 0);
}
