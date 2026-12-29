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

import { memo, useState } from 'react';

import styles from './index.module.less';

// Bound the number of inline runs even during uninterrupted high-rate streams.
const MaxActiveRuns = 32;

export const StreamingText = memo(function StreamingText({
  text,
}: {
  text: string;
}) {
  // A newly mounted Markdown leaf may already contain restored text.
  // Animate only subsequent appends, keeping each run's key stable.
  const [{ previous, offsets }, setRuns] = useState(() => ({
    previous: text,
    offsets: [text.length],
  }));
  if (previous !== text) {
    setRuns({
      previous: text,
      offsets: text.startsWith(previous)
        ? [...offsets.slice(-MaxActiveRuns), text.length]
        : [text.length],
    });
  }

  function settleRuns() {
    setRuns({ previous: text, offsets: [text.length] });
  }

  return (
    <>
      {text.slice(0, offsets[0])}
      {offsets.slice(1).map((to, index) => (
        <span
          key={offsets[index]}
          onAnimationEnd={to === text.length ? settleRuns : undefined}
          className={`${styles.streamingText} motion-safe:animate-chat-char-in`}
        >
          {text.slice(offsets[index], to)}
        </span>
      ))}
    </>
  );
});
