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

// Small count pill for leaf nodes whose facts are inspectable (e.g. a tree
// cluster's claim count). Hidden when zero/undefined so structural nodes stay
// uncluttered. Claim-domain on purpose: the shared TreeView accepts any
// `badge?: React.ReactNode` slot, and this is the concrete badge the
// structure-graph tree feeds into it.
export function ClaimBadge({ value }: { value?: number }) {
  if (typeof value !== 'number' || value <= 0) return null;
  return (
    <span className="shrink-0 rounded-full bg-accent/15 px-1.5 py-0.5 text-[10px] leading-none text-accent-foreground">
      {value}
    </span>
  );
}
