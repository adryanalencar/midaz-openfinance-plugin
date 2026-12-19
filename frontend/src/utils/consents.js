const EXPIRING_DAYS = 30;

/** Dias até o vencimento, calculados a partir da data real de expiração. */
export function daysUntil(date) {
  if (!date) return null;
  const t = new Date(date).getTime();
  if (Number.isNaN(t)) return null;
  return Math.ceil((t - Date.now()) / (24 * 60 * 60 * 1000));
}

export function consentBadge(consent) {
  const days = daysUntil(consent.expiresAt);
  if (consent.status && consent.status !== 'ACTIVE') return { variant: 'danger', label: consent.status };
  if (days !== null && days <= 0) return { variant: 'danger', label: 'Expirada' };
  if (days !== null && days <= EXPIRING_DAYS) return { variant: 'warning', label: 'Renovação Próxima' };
  return { variant: 'lime', label: 'Autorização Ativa' };
}
