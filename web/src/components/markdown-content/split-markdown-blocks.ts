/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

const ReferenceDefReg = /(?:^|\n)[ \t]*(?:>[ \t]*)*\[[^\]]+\]:\s*\S/;
const FenceStartReg = /^ {0,3}(`{3,}|~{3,})([^\r]*)\r?$/;
const MathDollarOpenReg = /^ {0,3}(\${2,})(?:[^$\n]*)?$/;
const MathDollarCloseReg = /^ {0,3}(\${2,})\s*$/;
const MathBracketOpenReg = /^\s*\\{1,2}\[\s*$/;
const MathBracketCloseReg = /^\s*\\{1,2}\]\s*$/;
const HtmlBlockOpenReg =
  /<(?:details|table|div|section|article|aside|header|footer|main|nav|figure|figcaption|ul|ol|dl|pre|blockquote|form|fieldset|address|hgroup|search)\b/gi;
const HtmlBlockCloseReg =
  /<\/(?:details|table|div|section|article|aside|header|footer|main|nav|figure|figcaption|ul|ol|dl|pre|blockquote|form|fieldset|address|hgroup|search)>/gi;
const ListItemStartReg = /^\s{0,3}(?:[-*+]|\d+[.)])(?:\s|$)/;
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

/** Strips CommonMark inline code spans (matching exact backtick run lengths). */
function stripInlineCodeSpans(line: string): string {
  if (!line.includes('`')) return line;
  let out = '';
  let i = 0;
  const len = line.length;
  while (i < len) {
    if (line[i] === '`') {
      let tickEnd = i;
      while (tickEnd < len && line[tickEnd] === '`') tickEnd++;
      const tickLen = tickEnd - i;
      let pos = tickEnd;
      let closedAt = -1;
      while (pos < len) {
        if (line[pos] === '`') {
          let runEnd = pos;
          while (runEnd < len && line[runEnd] === '`') runEnd++;
          if (runEnd - pos === tickLen) {
            closedAt = runEnd;
            break;
          }
          pos = runEnd;
          continue;
        }
        pos++;
      }
      if (closedAt !== -1) {
        i = closedAt;
        continue;
      }
      out += line.slice(i, tickEnd);
      i = tickEnd;
      continue;
    }
    out += line[i];
    i++;
  }
  return out;
}

/**
 * Strips HTML comment text from a single line while updating whether an HTML
 * comment remains open past the end of the line.
 */
function stripHtmlCommentsOnLine(
  line: string,
  inComment: boolean,
): { visible: string; inComment: boolean } {
  let visible = '';
  let pos = 0;
  let open = inComment;
  while (pos < line.length) {
    if (open) {
      const closeIdx = line.indexOf('-->', pos);
      if (closeIdx === -1) {
        return { visible, inComment: true };
      }
      pos = closeIdx + 3;
      open = false;
    } else {
      const openIdx = line.indexOf('<!--', pos);
      if (openIdx === -1) {
        visible += line.slice(pos);
        return { visible, inComment: false };
      }
      visible += line.slice(pos, openIdx);
      pos = openIdx + 4;
      open = true;
    }
  }
  return { visible, inComment: open };
}

/**
 * Splits a Markdown string into independent top-level blocks on blank lines
 * while keeping fenced code blocks, display math (`$$+` / `\[...\]`), raw
 * HTML container blocks and HTML comments, loose/nested lists, indented code,
 * and multi-paragraph blockquotes intact.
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
  let mathDollarLen = 0;
  let inBracketMath = false;
  let inHtmlComment = false;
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
      mathDollarLen === 0 &&
      !inBracketMath &&
      !inHtmlComment &&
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

    // Track fenced code blocks (``` or ~~~) per CommonMark (0-3 leading spaces).
    if (fenceChar) {
      const closeReg = new RegExp(`^ {0,3}${fenceChar}{${fenceLen},}\\s*$`);
      if (closeReg.test(line)) {
        fenceChar = '';
        fenceLen = 0;
      }
      continue;
    }

    if (!inHtmlComment) {
      const fenceMatch = FenceStartReg.exec(line);
      if (
        fenceMatch &&
        (fenceMatch[1][0] !== '`' || !fenceMatch[2].includes('`'))
      ) {
        fenceChar = fenceMatch[1][0];
        fenceLen = fenceMatch[1].length;
        continue;
      }

      // Track standalone $$+ / \[...\] display math blocks (preserving opening
      // fence length; opening fences may carry info metadata, closing may not).
      if (mathDollarLen === 0) {
        const mathOpenMatch = MathDollarOpenReg.exec(line);
        if (mathOpenMatch) {
          mathDollarLen = mathOpenMatch[1].length;
          continue;
        }
      } else {
        const mathCloseMatch = MathDollarCloseReg.exec(line);
        if (mathCloseMatch && mathCloseMatch[1].length >= mathDollarLen) {
          mathDollarLen = 0;
          continue;
        }
      }
      if (!inBracketMath && MathBracketOpenReg.test(line)) {
        inBracketMath = true;
        continue;
      }
      if (inBracketMath && MathBracketCloseReg.test(line)) {
        inBracketMath = false;
        continue;
      }
    }

    // Track HTML comments and raw HTML container depth, ignoring inline code spans.
    const lineWithoutInlineCode = stripInlineCodeSpans(line);
    const commentState = stripHtmlCommentsOnLine(
      lineWithoutInlineCode,
      inHtmlComment,
    );
    inHtmlComment = commentState.inComment;

    const visibleLine = commentState.visible;
    const opens = visibleLine.match(HtmlBlockOpenReg)?.length ?? 0;
    const closes = visibleLine.match(HtmlBlockCloseReg)?.length ?? 0;
    if (opens || closes) {
      htmlDepth = Math.max(0, htmlDepth + opens - closes);
    }

    if (!inHtmlComment && ListItemStartReg.test(line)) {
      inList = true;
    }
  }

  if (current.length > 0) {
    flush();
  }

  return blocks.length > 0 ? blocks : [content];
}
