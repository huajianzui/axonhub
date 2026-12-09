/**
 * Display rules for Antigravity quota.
 *
 * Antigravity reports rate limits per capacity pool. The daily host returns a
 * Gemini pool, a Claude and GPT pool, and a separate Gemini 4 Argon weekly
 * bucket. Claude 5.5 draws from the Claude and GPT pool, so that pool is shown
 * alongside the others.
 */

/**
 * Every pool is drawn. An empty list stays empty so the panel can say the
 * summary was unavailable.
 */
export function selectAntigravityDisplayLimits<T extends { readonly group?: string }>(
  limits: readonly T[]
): readonly T[] {
  return limits;
}

export function antigravityQuotaCaption(group: string | undefined, windowLabel: string): string {
  if (group && windowLabel) return `${group} · ${windowLabel}`;
  return group || windowLabel;
}
