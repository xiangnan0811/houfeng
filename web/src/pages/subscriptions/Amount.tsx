/** 金额统一为“币种 + 数字”：币种收小，数字承担阅读。文本内容与 formatMoney 一致。 */
export function Amount({ value, currency, per }: { value: number | null | undefined; currency: string; per?: string }) {
  if (value == null || Number.isNaN(value)) return <span className="sub-amount sub-amount--unknown">金额待核对</span>
  return (
    <span className="sub-amount">
      <small>{currency || '---'} </small>{value.toFixed(2)}{per ? <small className="sub-amount__per">/{per}</small> : null}
    </span>
  )
}
