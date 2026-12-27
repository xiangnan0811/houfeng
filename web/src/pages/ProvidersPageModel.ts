import type { CreateProviderInput } from '../lib/types'
import { parseLabels } from './assetPageUtils'

export type ProviderFormState = {
  name: string
  website: string
  panelURL: string
  accountHint: string
  country: string
  rating: string
  labels: string
  note: string
}

export function buildProviderInput(form: ProviderFormState): CreateProviderInput {
  if (form.name.trim() === '') throw new Error('服务商名称不能为空。')
  const rating = form.rating.trim() === '' ? null : Number(form.rating.trim())
  if (rating != null && (!Number.isInteger(rating) || rating < 1 || rating > 5)) {
    throw new Error('评分必须为 1 到 5。')
  }
  return {
    name: form.name.trim(),
    website: form.website.trim(),
    panel_url: form.panelURL.trim(),
    account_hint: form.accountHint.trim(),
    country: form.country.trim(),
    rating,
    labels: parseLabels(form.labels),
    note: form.note.trim(),
  }
}
