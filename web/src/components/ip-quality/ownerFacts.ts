import type { IPQualityProductView, IPQualityProviderResult, IPQualitySummary, VPSIPQualityReport } from '../../lib/types'
import { providerSucceeded } from './ipQualityPresentation'
import { agreedCountry,agreedValue,enrichmentGap,ipTypeView,legacyGeoStatusLabel,locationRows,providerMethodLabel,usageTypeLabel,vendorGroups,type AgreedValue } from './ipQualityProductPresentation'
type Facts = {report:VPSIPQualityReport,summary:IPQualitySummary,product:IPQualityProductView|null}
export type Evidence = { provider: string, method: string | null, value: string }
export type OwnerFacts = ReturnType<typeof ownerFacts>

export function ownerFacts({ report, summary, product }: Facts) {
  const rows = product ? product.providers : report.provider_results
  const places = locationRows(rows)
  const primaries = vendorGroups(rows).map((group) => group.primary).filter(providerSucceeded)
  const evidence = (pick: (row: IPQualityProviderResult) => string): Evidence[] => primaries
    .map((row) => ({ provider: row.provider, method: providerMethodLabel(row), value: pick(row).trim() })).filter((item) => item.value !== '')
  const registeredPick = (row: IPQualityProviderResult) => (row.details?.registered_country_code ?? '').toUpperCase()
  const companyPick = (row: IPQualityProviderResult) => row.details?.company_name ?? ''
  const type = product?.summary.ip_type ?? null
  // 注册地只认真实注册国家；滥用联系国家、ASN 与组织国家都不冒充。
  const registered: AgreedValue = type?.basis === 'registered_country' && type.comparison_country_code
    ? { value: type.comparison_country_code, discrepant: false } : agreedValue(primaries.map(registeredPick))
  const asn = product?.asn.status === 'success' ? product.asn : null
  const number = asn ? asn.number : (summary.asn ?? '')
  return {
    asn, registration: product?.registration.status === 'success' ? product.registration : null,
    number: number && !number.toUpperCase().startsWith('AS') ? `AS${number}` : number,
    organization: asn ? asn.name : (summary.organization ?? ''),
    missing: product && !asn ? enrichmentGap(product) : '—',
    gap: enrichmentGap(product),
    registered, registeredEvidence: evidence(registeredPick),
    country: agreedCountry(places), legacyRegion: (summary.use_region_code || summary.use_region_name || '').trim(),
    region: agreedValue(places.map((row) => row.region)), city: agreedValue(places.map((row) => row.city)),
    usage: agreedValue(primaries.map((row) => usageTypeLabel(row.usage_type) ?? '')),
    company: agreedValue(primaries.map((row) => usageTypeLabel(row.company_type) ?? '')),
    companyName: agreedValue(primaries.map(companyPick)), companyEvidence: evidence(companyPick),
    ipType: ipTypeView(product?.summary ?? null),
    legacyGeo: product && !type ? legacyGeoStatusLabel(product.summary.geo_status) : null,
  }
}

