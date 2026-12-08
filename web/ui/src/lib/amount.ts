/**
 * Amounts as they're typed: a number written any usual way, or a sum to work
 * out, such as 36.8-0.31 (36.49), 3×12.5 or (20+15)/2.
 */

/** "12.5", "¥1,200", "1 200,50", "(12.50)", "36.8-0.31" → a number; NaN when it isn't one. */
export function parseAmount(s: string): number {
  const f = formula(s)
  if (f !== null) return evaluate(f)
  let t = s.trim()
  const paren = /^\(.*\)$/.test(t)
  t = t.replace(/[^\d.,\-−]/g, "").replace("−", "-")
  if (t === "" || t === "-") return NaN
  const n = number(t)
  return paren ? -Math.abs(n) : n
}

/** Whether what's typed is a sum to work out, not one number. */
export function isFormula(s: string): boolean {
  return formula(s) !== null
}

/**
 * What a sum comes to, as it's written in the field once it's left
 * ("36.8-0.31" → "36.49"); anything else is kept as typed.
 */
export function settleAmount(s: string): string {
  if (!isFormula(s)) return s
  const n = parseAmount(s)
  return Number.isFinite(n) ? n.toFixed(2) : s
}

/** One number: "1,200" and "1.200,50" as well as "1200.50". */
function number(t: string): number {
  if (/,\d{1,2}$/.test(t) && !t.includes(".")) t = t.replace(/\./g, "").replace(",", ".")
  t = t.replace(/,/g, "")
  if (!/^-?(\d+\.?\d*|\.\d+)$/.test(t)) return NaN
  return Number(t)
}

/**
 * The sum in what's typed, with full-width and typographic signs made plain
 * and currency signs and spaces dropped; null when there's no sign between
 * two numbers (a lone "-12" or "(12.50)" is one number).
 */
function formula(s: string): string | null {
  const t = s
    .replace(/[\uFF01-\uFF5E]/g, (c) => String.fromCharCode(c.charCodeAt(0) - 0xfee0))
    .replace(/[−–—]/g, "-")
    .replace(/×/g, "*")
    .replace(/÷/g, "/")
    .replace(/[^\d.,+\-*/()%]/g, "")
  return /[\d.)][+\-*/]/.test(t) ? t : null
}

/** Works out a sum of + − × ÷ and brackets, to the cent; NaN when it can't be. */
function evaluate(src: string): number {
  // Anything else left (a %) is a token no number reads, so the sum comes to NaN.
  const tokens = src.match(/[\d.,]+|./g) ?? []
  let i = 0
  const peek = () => tokens[i]
  // sum := term (("+" | "-") term)*
  const sum = (): number => {
    let v = term()
    while (peek() === "+" || peek() === "-") v = tokens[i++] === "+" ? v + term() : v - term()
    return v
  }
  // term := factor (("*" | "/") factor)*
  const term = (): number => {
    let v = factor()
    while (peek() === "*" || peek() === "/") v = tokens[i++] === "*" ? v * factor() : v / factor()
    return v
  }
  // factor := ("+" | "-") factor | "(" sum ")" | number
  const factor = (): number => {
    const tok = tokens[i++]
    if (tok === "-") return -factor()
    if (tok === "+") return factor()
    if (tok === "(") {
      const v = sum()
      return tokens[i++] === ")" ? v : NaN
    }
    return tok === undefined || tok === ")" || "*/".includes(tok) ? NaN : number(tok)
  }
  const v = sum()
  if (i !== tokens.length || !Number.isFinite(v)) return NaN
  // To the cent, past binary fractions: 36.8-0.31 is 36.489999… in floating point.
  return Math.sign(v) * Math.round(Number((Math.abs(v) * 100).toPrecision(12))) / 100
}
