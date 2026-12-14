/** Direction for Persian UI; preserve explicit direction overrides. */
export function persianDirection(language?: string): 'rtl' | undefined {
  return /^fa(?:-|$)/i.test(language ?? '') ? 'rtl' : undefined;
}
