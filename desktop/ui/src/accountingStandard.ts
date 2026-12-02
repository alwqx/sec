// legacyStandard 判断一期是不是会计准则切换之前的期间：报表拼接了转用 IFRS 之前的 US GAAP 年报时，各期带 standard，
// 和最近的准则 current 不同的期间标 †。没有拼接时各期没有 standard，都不标。
export function legacyStandard(standard: string | undefined, current: string | undefined): boolean {
  return !!standard && !!current && standard !== current
}

// legacyMark 是切换前期间的标注符号。
export const legacyMark = '†'
