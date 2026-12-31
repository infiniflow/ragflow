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

import classNames from 'classnames';
import { usePptPreview } from './use-ppt-preview';

interface PptPreviewerProps {
  className?: string;
  url: string;
}

export const PptPreviewer: React.FC<PptPreviewerProps> = ({
  className,
  url,
}) => {
  const { containerRef } = usePptPreview(url);

  return (
    <div
      ref={containerRef}
      className={classNames(
        'ppt-previewer relative h-full w-full overflow-x-hidden overflow-y-auto rounded-md border border-border-normal bg-background-paper p-4 [scrollbar-gutter:stable]',
        // Preserve the slide renderer's image dimensions inside its crop boxes.
        '[&_.pptx-preview-slide-wrapper_img]:max-w-none [&_.pptx-preview-slide-wrapper_img]:[height:revert-layer]',
        className,
      )}
    />
  );
};
