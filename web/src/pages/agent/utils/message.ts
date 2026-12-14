// TODO: This is caused by `useSendMessageBySSE`; it is recommended to sort out the logic.
export const receiveMessageError = (res: any) =>
  res &&
  (res?.response.status !== 200 ||
    (typeof res?.data?.code === 'number' && res.data.code !== 0));

/**
 * Message accepts text/content strings or content arrays; every entry must
 * be a non-blank string to match backend execution validation.
 */
export function isEmptyMessageContent(content?: unknown): boolean {
  if (typeof content === 'string') {
    return content.trim() === '';
  }
  return (
    !Array.isArray(content) ||
    content.length === 0 ||
    content.some((item) => typeof item !== 'string' || item.trim() === '')
  );
}
