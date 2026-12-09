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

import { CSSProperties } from 'react';
import { CanvasBackgroundSetting } from './canvas-background';

const CanvasDotsStyle = {
  backgroundImage:
    'radial-gradient(circle, rgb(var(--text-secondary)) 1px, transparent 1px)',
  backgroundSize: '16px 16px',
  filter: 'blur(1px)',
};

export function AgentBackground({
  setting,
}: {
  setting?: CanvasBackgroundSetting | null;
}) {
  const mode = setting?.mode ?? 'default';
  const solid =
    mode === 'color' && setting?.color
      ? setting.color
      : 'rgb(var(--bg-canvas))';
  const image = mode === 'image' ? setting?.image : undefined;
  const surfaceStyle: CSSProperties = image
    ? {
        backgroundColor: setting?.color || 'rgb(var(--bg-canvas))',
        backgroundImage: `url("${image}")`,
        backgroundPosition: 'center',
        backgroundRepeat: 'no-repeat',
        backgroundSize: 'cover',
      }
    : { backgroundColor: solid };

  return (
    <>
      <div
        aria-hidden
        className="react-flow__background absolute inset-0 rounded-lg"
        style={surfaceStyle}
      />
      {mode === 'default' ? (
        <div
          aria-hidden
          className="pointer-events-none absolute inset-0 z-0 rounded-lg"
          style={CanvasDotsStyle}
        />
      ) : null}
    </>
  );
}
