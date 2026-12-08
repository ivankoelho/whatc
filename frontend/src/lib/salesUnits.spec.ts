import { describe, expect, it } from 'vitest'
import { SALES_UNITS, SALES_UNIT_ABBR, formatQuantity, parseDecimalInput, unitAbbr } from './salesUnits'

describe('parseDecimalInput', () => {
  it('accepts a comma or a dot as the decimal separator', () => {
    expect(parseDecimalInput('1799,99')).toBe(1799.99)
    expect(parseDecimalInput('1799.99')).toBe(1799.99)
    expect(parseDecimalInput(' 12,5 ')).toBe(12.5)
  })

  it('reads dots as thousands separators when there is a comma', () => {
    expect(parseDecimalInput('1.799,99')).toBe(1799.99)
    expect(parseDecimalInput('1.234.567,8')).toBe(1234567.8)
  })

  it('keeps empty as not filled in and rejects garbage or negatives', () => {
    expect(parseDecimalInput('')).toBeUndefined()
    expect(parseDecimalInput('abc')).toBeNaN()
    expect(parseDecimalInput('1,2,3')).toBeNaN()
    expect(parseDecimalInput('-5')).toBeNaN()
  })
})

describe('unit abbreviations', () => {
  it('has a short form for every unit', () => {
    expect(SALES_UNITS.map(unitAbbr)).toEqual(['UN', 'M', 'M²', 'KG', 'PCT', 'CX'])
    expect(Object.keys(SALES_UNIT_ABBR).sort()).toEqual([...SALES_UNITS].sort())
  })

  it('formats quantities with the short form', () => {
    expect(formatQuantity(12.5, 'M2')).toBe('12,5 M²')
    expect(formatQuantity(3, 'CX')).toBe('3 CX')
    expect(formatQuantity(1000, 'KG')).toBe('1.000 KG')
    expect(formatQuantity(7, null)).toBe('7')
    expect(formatQuantity(null, 'UN')).toBe('—')
  })

  it('leaves an unknown code and no unit readable', () => {
    expect(unitAbbr('XYZ')).toBe('XYZ')
    expect(unitAbbr(undefined)).toBe('')
  })
})
