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

import { IS_DESKTOP_BUILD } from '@/constants/build-target';
import { useEffect, useState } from 'react';

// One probe per page session shared by sidebar/footer/route guard. Deliberately
// uses plain fetch rather than a React Query hook so it works in any component
// or test tree without requiring a QueryClientProvider. Failures resolve to
// false, never throwing into render.
let probePromise: Promise<boolean> | null = null;
let confirmedDesktop = IS_DESKTOP_BUILD;

function probeDesktopCapability(): Promise<boolean> {
  if (!probePromise) {
    probePromise = fetch('/api/v1/capabilities', { credentials: 'include' })
      .then((res) => (res.ok ? res.json() : null))
      .then((body) => {
        const isDesktop = Boolean(body?.data?.desktop);
        if (isDesktop) confirmedDesktop = true;
        return isDesktop;
      })
      .catch(() => false);
  }
  return probePromise;
}

// isDesktopRuntimeConfirmed is a synchronous, non-hook check for plain utility
// functions (such as redirectToLogin) once a background probe has confirmed
// the backend is desktop. It lazily starts the probe if not started yet.
export function isDesktopRuntimeConfirmed(): boolean {
  if (!probePromise && !IS_DESKTOP_BUILD) {
    void probeDesktopCapability();
  }
  return confirmedDesktop;
}

// For Jest tests that need to reset the module-level cache between cases.
export function resetDesktopCapabilityProbeForTests() {
  probePromise = null;
  confirmedDesktop = IS_DESKTOP_BUILD;
}

/**
 * True for a desktop build OR whenever the connected backend reports itself as
 * a desktop build. The runtime check covers `npm run dev` started in server mode
 * before the desktop sidecar began listening on the proxy port: as soon as the
 * backend answers desktop=true, server-only menu items and routes are hidden.
 * Server backends always answer desktop=false, so server UI is unchanged.
 */
export function useIsDesktopRuntime(): boolean {
  const [runtimeDesktop, setRuntimeDesktop] = useState(false);

  useEffect(() => {
    if (IS_DESKTOP_BUILD) {
      return;
    }
    let active = true;
    void probeDesktopCapability().then((isDesktop) => {
      if (active && isDesktop) {
        setRuntimeDesktop(true);
      }
    });
    return () => {
      active = false;
    };
  }, []);

  return IS_DESKTOP_BUILD || runtimeDesktop;
}

// Server-only top-level path prefixes that have no counterpart in the desktop
// route table (Studio, Library (/files), Team, agent canvas, skills, server
// integration data-source / chat-channel pages).
const SERVER_ONLY_PREFIXES = [
  '/agents',
  '/agent-templates',
  '/agent',
  '/pipeline',
  '/files',
  '/team',
  '/skills',
  '/compilation-templates',
  '/explore',
  '/user-setting/team',
  '/user-setting/data-source',
  '/user-setting/chat-channel',
  '/user-setting/plan',
  '/integrations/data-source',
  '/integrations/chat-channel',
];

// isServerOnlyDesktopPath reports whether pathname is a server-only route that
// must not be rendered while running against a desktop backend. Paths unique to
// datasets such as /dataset/files/:id are not matched (/files is segment-bound).
export function isServerOnlyDesktopPath(pathname: string): boolean {
  return SERVER_ONLY_PREFIXES.some(
    (p) => pathname === p || pathname.startsWith(`${p}/`),
  );
}
