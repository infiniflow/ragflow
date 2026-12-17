const ReferenceDefReg = /(?:^|\n)\s*\[[^\]]+\]:\s/;
const FenceStartReg = /^\s{0,3}(`{3,}|~{3,})/;
const MathDollarLineReg = /^\s*\$\$\s*$/;
const MathBracketOpenReg = /^\s*\\\[\s*$/;
const MathBracketCloseReg = /^\s*\\\]\s*$/;
const HtmlBlockOpenReg = /<(?:details|table)\b/gi;
const HtmlBlockCloseReg = /<\/(?:details|table)>/gi;

/**
 * Splits a Markdown string into independent top-level blocks on blank lines
 * while keeping fenced code blocks, display math (`$$` / `\[...\]`), and raw
 * HTML `<details>`/`<table>` blocks intact.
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

  const flush = () => {
    const joined = current.join('\n');
    if (joined.trim().length > 0) {
      blocks.push(joined);
    }
    current = [];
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
        flush();
      }
      continue;
    }

    current.push(line);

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

    // Track raw HTML <details> / <table> depth.
    const opens = line.match(HtmlBlockOpenReg)?.length ?? 0;
    const closes = line.match(HtmlBlockCloseReg)?.length ?? 0;
    if (opens || closes) {
      htmlDepth = Math.max(0, htmlDepth + opens - closes);
    }
  }

  if (current.length > 0) {
    flush();
  }

  return blocks.length > 0 ? blocks : [content];
}
