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

import { useMouse } from 'ahooks';
import { useCallback, useEffect, useRef, useState } from 'react';

export function useMoveNote() {
  const ref = useRef<SVGSVGElement>(null);
  const mouse = useMouse();
  const [imgVisible, setImgVisible] = useState(false);

  const toggleVisible = useCallback((visible: boolean) => {
    setImgVisible(visible);
  }, []);

  const showImage = useCallback(() => {
    toggleVisible(true);
  }, [toggleVisible]);

  const hideImage = useCallback(() => {
    toggleVisible(false);
  }, [toggleVisible]);

  useEffect(() => {
    if (ref.current) {
      ref.current.style.top = `${mouse.clientY - 70}px`;
      ref.current.style.left = `${mouse.clientX + 10}px`;
    }
  }, [mouse.clientX, mouse.clientY]);

  return {
    ref,
    showImage,
    hideImage,
    mouse,
    imgVisible,
  };
}
