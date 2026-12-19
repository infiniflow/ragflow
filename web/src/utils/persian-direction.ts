/** Keep non-Persian and unresolved languages on the existing LTR default. */
export function persianDirection(resolvedLanguage?: string): 'rtl' | 'ltr' {
  return /^fa(?:-|$)/i.test(resolvedLanguage ?? '') ? 'rtl' : 'ltr';
}
