import { describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import pt from '@/i18n/locales/pt-BR.json'
import en from '@/i18n/locales/en.json'
import { crmErrorMessage } from './crmErrors'

const i18n = createI18n({ legacy: false, locale: 'pt-BR', messages: { 'pt-BR': pt, en } })
const t = i18n.global.t
const api = (status: number, message?: string, data?: unknown) => ({ isAxiosError: true, response: { status, data: { message, data } } })
const E = pt.crmDeals.errors

describe('crmErrorMessage (M5)', () => {
  // Every text the stage and move endpoints send today, exactly as the backend writes it.
  const known: [string, string][] = [
    ['name is required', E.nameRequired],
    ['name must have at most 100 characters', E.nameTooLong],
    ['color must be #RRGGBB', E.colorInvalid],
    ['sla_days must be between 1 and 365', E.slaInvalid],
    ['requires_direcionamento must be true or false', E.direcionamentoInvalid],
    ['nothing to update: send name, color, requires_direcionamento or sla_days', E.nothingToUpdate],
    ['A stage with this name already exists in the pipeline', E.nameTaken],
    ['ids must list every stage of the pipeline exactly once', E.orderIncomplete],
    ['Invalid move_to_stage_id', E.destinationInvalid],
    ['move_to_stage_id must be another live stage of the same pipeline', E.destinationInvalid],
    ['The last stage of a pipeline cannot be deleted', E.lastStage],
    ['The stage has deals; choose a stage to move them to (move_to_stage_id)', E.stageHasDeals],
    ['The destination already stands for another legacy stage; choose another destination', E.destinationLegacyTaken],
    ['This stage stands for a legacy stage; choose a stage to inherit it (move_to_stage_id)', E.legacyNeedsHeir],
    ['Stage not found', E.stageNotFound],
    ['Invalid stage', E.invalidStage],
    ['Only open opportunities can change stage', E.notOpen],
  ]
  it.each(known)('translates %s', (message, want) => {
    expect(crmErrorMessage(api(400, message), 'fallback', t)).toBe(want)
  })

  it('keeps the deal count of "the stage has deals" (it comes in data.deals, not in the text)', () => {
    const e = api(409, 'The stage has deals; choose a stage to move them to (move_to_stage_id)', { deals: 3 })
    expect(crmErrorMessage(e, 'fallback', t)).toBe(t('crmDeals.errors.stageHasDealsCount', { count: 3 }))
    expect(crmErrorMessage(e, 'fallback', t)).toContain('3')
  })

  it('an unknown message is shown exactly as it came', () => {
    expect(crmErrorMessage(api(400, 'something new from the server'), 'fallback', t)).toBe('something new from the server')
    expect(crmErrorMessage(new Error('Network Error'), 'fallback', t)).toBe('Network Error')
  })

  it('no message at all: the generic text', () => {
    expect(crmErrorMessage(api(500), 'fallback', t)).toBe('fallback')
    expect(crmErrorMessage(undefined, 'fallback', t)).toBe('fallback')
  })

  it('matches the whole text only: a longer or different-case message is not taken for a known one', () => {
    expect(crmErrorMessage(api(400, 'Name is required'), 'fallback', t)).toBe('Name is required')
    expect(crmErrorMessage(api(400, 'contact_id is required'), 'fallback', t)).toBe('contact_id is required')
  })

  it('every key exists in both locales', () => {
    expect(Object.keys(en.crmDeals.errors).sort()).toEqual(Object.keys(pt.crmDeals.errors).sort())
  })
})
