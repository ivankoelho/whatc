// Closed list of units an opportunity's quantities can use. Mirrors
// models.SalesUnitsOfMeasure on the backend, which is the source of truth and
// rejects anything else; labels live in i18n under sales.units.<code>.
export const SALES_UNITS = ['UN', 'M', 'M2', 'KG', 'PCT', 'CX'] as const
export type SalesUnitOfMeasure = (typeof SALES_UNITS)[number]

// The short form shown wherever a unit appears (quantities, and next to the full name from i18n
// sales.units.<code> in the selects).
export const SALES_UNIT_ABBR: Record<SalesUnitOfMeasure, string> = { UN: 'UN', M: 'M', M2: 'M²', KG: 'KG', PCT: 'PCT', CX: 'CX' }

export function unitAbbr(unit?: string | null): string {
  if (!unit) return ''
  return SALES_UNIT_ABBR[unit as SalesUnitOfMeasure] ?? unit
}

// Quantities are numeric(14,3): at most 3 decimals.
export function formatQuantity(quantity?: number | null, unit?: string | null): string {
  if (quantity == null) return '—'
  const n = new Intl.NumberFormat('pt-BR', { maximumFractionDigits: 3 }).format(quantity)
  return unit ? `${n} ${unitAbbr(unit)}` : n
}

// Parses what a user types in a decimal field: "12,5", "12.5" or "1.799,99".
// With a comma the dots are thousands separators (pt-BR); without one a dot is
// the decimal point. '' -> undefined (not filled in); unparseable or negative -> NaN.
export function parseDecimalInput(raw: string): number | undefined {
  let s = raw.trim()
  if (s.includes(',')) s = s.replace(/\./g, '').replace(',', '.')
  if (s === '') return undefined
  const n = Number(s)
  return Number.isFinite(n) && n >= 0 ? n : NaN
}
