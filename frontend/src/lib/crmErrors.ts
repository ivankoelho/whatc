import { getErrorMessage } from '@/lib/api-utils'

// M5: the stage and move endpoints answer 400/409 with fixed English texts. Each known text, matched whole, becomes
// a translation; anything else is shown exactly as it came, and no text at all gives the screen's generic message.
// ponytail: matches the backend's literal texts; if one changes it shows in English again (nothing breaks). Error
// codes in the API would remove that, and are a contract change of their own.
const KNOWN: Record<string, string> = {
  'name is required': 'nameRequired',
  'name must have at most 100 characters': 'nameTooLong',
  'color must be #RRGGBB': 'colorInvalid',
  'sla_days must be between 1 and 365': 'slaInvalid',
  'requires_direcionamento must be true or false': 'direcionamentoInvalid',
  'nothing to update: send name, color, requires_direcionamento or sla_days': 'nothingToUpdate',
  'A stage with this name already exists in the pipeline': 'nameTaken',
  'ids must list every stage of the pipeline exactly once': 'orderIncomplete',
  'Invalid move_to_stage_id': 'destinationInvalid',
  'move_to_stage_id must be another live stage of the same pipeline': 'destinationInvalid',
  'The last stage of a pipeline cannot be deleted': 'lastStage',
  'The stage has deals; choose a stage to move them to (move_to_stage_id)': 'stageHasDeals',
  'The destination already stands for another legacy stage; choose another destination': 'destinationLegacyTaken',
  'This stage stands for a legacy stage; choose a stage to inherit it (move_to_stage_id)': 'legacyNeedsHeir',
  'Stage not found': 'stageNotFound',
  'Invalid stage': 'invalidStage',
  'Only open opportunities can change stage': 'notOpen',
}

type Translate = (key: string, named?: Record<string, unknown>) => string

export function crmErrorMessage(error: unknown, fallback: string, t: Translate): string {
  const message = getErrorMessage(error, '')
  if (!message) return fallback
  const key = KNOWN[message]
  if (!key) return message
  if (key === 'stageHasDeals') {
    // The count comes in the 409's data, not in the text.
    const deals = (error as { response?: { data?: { data?: { deals?: unknown } } } })?.response?.data?.data?.deals
    if (typeof deals === 'number') return t('crmDeals.errors.stageHasDealsCount', { count: deals })
  }
  return t(`crmDeals.errors.${key}`)
}
