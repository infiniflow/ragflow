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

import { IReference } from '@/interfaces/database/chat';
import { currentReg, normalizeCitationDigits, showImage } from '@/utils/chat';

export interface ReferenceMatch {
  id: string;
  fullMatch: string;
  start: number;
  end: number;
}

export type ReferenceGroup = ReferenceMatch[];

export const CitationBadgeClassName =
  'mx-1 inline-flex h-4 items-center whitespace-nowrap rounded-full bg-bg-card px-1 align-middle text-xs font-light leading-none text-text-secondary';

export const findAllReferenceMatches = (text: string): ReferenceMatch[] => {
  const matches: ReferenceMatch[] = [];
  let match;
  while ((match = currentReg.exec(text)) !== null) {
    matches.push({
      id: normalizeCitationDigits(match[1]),
      fullMatch: match[0],
      start: match.index,
      end: match.index + match[0].length,
    });
  }
  return matches;
};

/**
 * Helper to group consecutive references
 */
export const groupConsecutiveReferences = (text: string): ReferenceGroup[] => {
  const matches = findAllReferenceMatches(text);
  // Construct a two-dimensional array to distinguish whether images are continuous.
  const groups: ReferenceGroup[] = [];

  if (matches.length === 0) return groups;

  let currentGroup: ReferenceGroup = [matches[0]];
  // A group with only one element contains non-contiguous images,
  // while a group with multiple elements contains contiguous images.
  for (let i = 1; i < matches.length; i++) {
    // If the end of the previous element equals the start of the current element,
    // it means that they are consecutive images.
    if (matches[i].start === currentGroup[currentGroup.length - 1].end) {
      currentGroup.push(matches[i]);
    } else {
      // Save current group and start a new one
      groups.push(currentGroup);
      currentGroup = [matches[i]];
    }
  }
  groups.push(currentGroup);

  return groups;
};

export const shouldShowCarousel = (
  group: ReferenceGroup,
  reference: IReference,
): boolean => {
  if (group.length < 2) return false; // Need at least 2 images for carousel

  return group.every((ref) => {
    const chunkIndex = Number(ref.id);
    const chunk = reference.chunks[chunkIndex];
    return chunk && showImage(chunk.doc_type);
  });
};
