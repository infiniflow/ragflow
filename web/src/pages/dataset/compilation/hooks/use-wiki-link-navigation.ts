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

import { useCallback, useState } from 'react';

export type NavEntry = {
  slug: string;
  title: string;
  pageType: string;
};

interface NavState {
  stack: NavEntry[];
  currentIndex: number;
}

export function useWikiLinkNavigation() {
  const [state, setState] = useState<NavState>({
    stack: [],
    currentIndex: -1,
  });

  const push = useCallback((entry: NavEntry) => {
    setState((prev) => ({
      stack: [...prev.stack.slice(0, prev.currentIndex + 1), entry],
      currentIndex: prev.currentIndex + 1,
    }));
  }, []);

  const goBack = useCallback(() => {
    setState((prev) => ({
      ...prev,
      currentIndex: Math.max(0, prev.currentIndex - 1),
    }));
  }, []);

  const reset = useCallback((entry: NavEntry) => {
    setState({ stack: [entry], currentIndex: 0 });
  }, []);

  const updateCurrentTitle = useCallback((title: string) => {
    setState((prev) => {
      if (prev.currentIndex < 0) return prev;
      const entry = prev.stack[prev.currentIndex];
      if (!entry || entry.title === title) return prev;
      const newStack = [...prev.stack];
      newStack[prev.currentIndex] = { ...entry, title };
      return { ...prev, stack: newStack };
    });
  }, []);

  const currentEntry =
    state.currentIndex >= 0 ? state.stack[state.currentIndex] : null;
  const previousEntry =
    state.currentIndex > 0 ? state.stack[state.currentIndex - 1] : null;
  const canGoBack = state.currentIndex > 0;

  return {
    currentEntry,
    previousEntry,
    canGoBack,
    push,
    goBack,
    reset,
    updateCurrentTitle,
  };
}
