import { createContext, memo, useContext, type ReactNode } from 'react';
import Markdown from 'react-markdown';

export const MarkdownReferenceRenderer = createContext<
  (text: string) => ReactNode
>((text) => text);

export const MarkdownReferenceText = ({ children }: { children: string }) =>
  useContext(MarkdownReferenceRenderer)(children);

export const MemoMarkdown = memo(Markdown);

/** Radix mounts this child when the citation preview actually opens. */
export function MarkdownReferencePreview({
  render,
}: {
  render: () => ReactNode;
}) {
  return render();
}
