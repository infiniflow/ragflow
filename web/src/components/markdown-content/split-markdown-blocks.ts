const ReferenceDefReg = /(?:^|\n)\s*\[[^\]]+\]:\s*\S/;
const FenceStartReg = /^\s{0,3}(`{3,}|~{3,})/;
const MathDollarLineReg = /^\s*\$\$\s*$/;
const MathBracketOpenReg = /^\s*\\\[\s*$/;
const MathBracketCloseReg = /^\s*\\\]\s*$/;
const HtmlBlockOpenReg =
  /<(?:details|table|div|section|ul|ol|pre|blockquote)\b/gi;
const HtmlBlockCloseReg =
  /<\/(?:details|table|div|section|ul|ol|pre|blockquote)>/gi;
const InlineCodeSpanReg = /`[^`]*`/g;
const ListItemStartReg = /^\s{0,3}(?:[-*+]|\d+[.)])\s/;
const IndentedContinuationReg = /^(?: {2,}|\t)/;
const IndentedCodeLineReg = /^(?: {4}|\t)/;
const BlockquoteLineReg = /^\s{0,3}>/;

function findNextNonEmptyLine(lines: string[], fromIndex: number): string {
  for (let j = fromIndex; j < lines.length; j++) {
    if (lines[j].trim().length > 0) {
      return lines[j];
    }
  }
  return '';
}

/**
 * Splits a Markdown string into independent top-level blocks on blank lines
 * while keeping fenced code blocks, display math (`$$` / `\[...\]`), raw
 * HTML `<details>`/`<table>` blocks, loose/nested lists, and multi-paragraph
 * blockquotes intact.
 *
 * Used to memoize completed prefix blocks during streaming so each 60fps tick
 * only re-parses the trailing active block instead of the full transcript.
 */
export function splitMarkdownBlocks(content: string): string[] {
  if (!content) return [''];

  // Reference-style link/footnote definitions span across blocks; keep intact.
  if (ReferenceDefReg.test(content)) {
    return [content];
  }

  const lines = content.split('\n');
  const blocks: string[] = [];
  let current: string[] = [];

  let fenceChar = '';
  let fenceLen = 0;
  let inDollarMath = false;
  let inBracketMath = false;
  let htmlDepth = 0;
  let inList = false;
  let lastNonEmptyLine = '';

  const flush = () => {
    const joined = current.join('\n');
    if (joined.trim().length > 0) {
      blocks.push(joined);
    }
    current = [];
    inList = false;
    lastNonEmptyLine = '';
  };

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];

    // Check blank line boundary only when outside multi-line containers.
    if (
      !fenceChar &&
      !inDollarMath &&
      !inBracketMath &&
      htmlDepth === 0 &&
      line.trim().length === 0
    ) {
      if (current.length > 0) {
        const nextLine = findNextNonEmptyLine(lines, i + 1);
        const keepListTogether =
          inList &&
          nextLine !== '' &&
          (ListItemStartReg.test(nextLine) ||
            IndentedContinuationReg.test(nextLine));
        const keepBlockquoteTogether =
          BlockquoteLineReg.test(lastNonEmptyLine) &&
          BlockquoteLineReg.test(nextLine);
        const keepIndentedCodeTogether =
          IndentedCodeLineReg.test(lastNonEmptyLine) &&
          IndentedCodeLineReg.test(nextLine);

        if (
          keepListTogether ||
          keepBlockquoteTogether ||
          keepIndentedCodeTogether
        ) {
          current.push(line);
          continue;
        }
        flush();
      }
      continue;
    }

    current.push(line);
    if (line.trim().length > 0) {
      lastNonEmptyLine = line;
    }

    // Track fenced code blocks (``` or ~~~).
    if (fenceChar) {
      const closeReg = new RegExp(`^\\s{0,3}${fenceChar}{${fenceLen},}\\s*$`);
      if (closeReg.test(line)) {
        fenceChar = '';
        fenceLen = 0;
      }
      continue;
    }

    const fenceMatch = FenceStartReg.exec(line);
    if (fenceMatch) {
      fenceChar = fenceMatch[1][0];
      fenceLen = fenceMatch[1].length;
      continue;
    }

    // Track standalone $$ / \[...\] display math blocks.
    if (MathDollarLineReg.test(line)) {
      inDollarMath = !inDollarMath;
      continue;
    }
    if (!inBracketMath && MathBracketOpenReg.test(line)) {
      inBracketMath = true;
      continue;
    }
    if (inBracketMath && MathBracketCloseReg.test(line)) {
      inBracketMath = false;
      continue;
    }

    // Track raw HTML <details> / <table> depth, ignoring tags inside inline code spans.
    const lineWithoutInlineCode = line.includes('`')
      ? line.replace(InlineCodeSpanReg, '')
      : line;
    const opens = lineWithoutInlineCode.match(HtmlBlockOpenReg)?.length ?? 0;
    const closes = lineWithoutInlineCode.match(HtmlBlockCloseReg)?.length ?? 0;
    if (opens || closes) {
      htmlDepth = Math.max(0, htmlDepth + opens - closes);
    }

    if (ListItemStartReg.test(line)) {
      inList = true;
    }
  }

  if (current.length > 0) {
    flush();
  }

  return blocks.length > 0 ? blocks : [content];
}
