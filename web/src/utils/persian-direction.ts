/** Apply direction only after i18next has resolved the loaded language. */
export function applyPersianDocumentDirection(
  root: Pick<HTMLElement, 'dir'>,
  resolvedLanguage?: string,
): void {
  root.dir = /^fa(?:-|$)/i.test(resolvedLanguage ?? '') ? 'rtl' : 'ltr';
}
