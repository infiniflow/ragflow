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

import { useCallback, useEffect, useState } from 'react';

type UseWikiEditorParams = {
  content: string;
  artifactSlug?: string;
};

export function useWikiEditor({ content, artifactSlug }: UseWikiEditorParams) {
  const [editedContent, setEditedContent] = useState(content);
  const [isDirty, setIsDirty] = useState(false);

  useEffect(() => {
    setEditedContent(content);
    setIsDirty(false);
  }, [content, artifactSlug]);

  const handleContentChange = useCallback(
    (value: string) => {
      setEditedContent(value);
      setIsDirty(value !== content);
    },
    [content],
  );

  const handleCancelEdit = useCallback(() => {
    setEditedContent(content);
    setIsDirty(false);
  }, [content]);

  const handleMarkAsSaved = useCallback(() => {
    setIsDirty(false);
  }, []);

  return {
    editedContent,
    isDirty,
    handleContentChange,
    handleCancelEdit,
    handleMarkAsSaved,
  };
}
