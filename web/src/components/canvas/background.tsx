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

import { parseCanvasBackground } from '@/components/canvas/canvas-background';
import {
  CanvasBackgroundMode,
  CanvasBackgroundSetting,
} from '@/interfaces/database/agent';

const CanvasBackgroundStyle = {
  backgroundColor: 'rgb(var(--bg-canvas))',
};

const CanvasDotsStyle = {
  backgroundImage:
    'radial-gradient(circle, rgb(var(--text-secondary)) 1px, transparent 1px)',
  backgroundSize: '16px 16px',
  filter: 'blur(1px)',
};

export function AgentBackground({
  setting,
}: {
  setting?: CanvasBackgroundSetting;
}) {
  const parsed = parseCanvasBackground(setting);
  if (parsed.mode === CanvasBackgroundMode.Color && parsed.color) {
    return (
      <div
        aria-hidden
        className="pointer-events-none absolute inset-0 z-0 rounded-lg"
        style={{ backgroundColor: parsed.color }}
      />
    );
  }
  if (parsed.mode === CanvasBackgroundMode.Image && parsed.image) {
    return (
      <div
        aria-hidden
        className="pointer-events-none absolute inset-0 z-0 rounded-lg"
        style={{
          backgroundColor: parsed.color ?? 'rgb(var(--bg-canvas))',
          backgroundImage: `url("${parsed.image}")`,
          backgroundPosition: 'center',
          backgroundSize: 'cover',
        }}
      />
    );
  }
  return (
    <>
      <div
        aria-hidden
        className="react-flow__background absolute inset-0 rounded-lg"
        style={CanvasBackgroundStyle}
      />
      <div
        aria-hidden
        className="pointer-events-none absolute inset-0 z-0 rounded-lg"
        style={CanvasDotsStyle}
      />
    </>
  );
}
