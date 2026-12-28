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

import { useQuery } from '@tanstack/react-query';
import { useFetchDocument } from './hooks';

export function getPreviewBusinessError(data: ArrayBuffer): string | null {
  const text = new TextDecoder().decode(data.slice(0, 64 * 1024)).trimStart();
  if (!text.startsWith('{')) return null;

  try {
    const parsed = JSON.parse(text) as { code?: unknown; message?: unknown };
    if (
      typeof parsed.code === 'number' &&
      parsed.code !== 0 &&
      typeof parsed.message === 'string'
    ) {
      return parsed.message;
    }
  } catch {
    // A document may legitimately start with an incomplete JSON-looking prefix.
  }
  return null;
}

const DocumentPreviewKeys = {
  file: (url: string) => ['document-preview', 'file', url] as const,
};

type PreviewFileState = {
  data: ArrayBuffer | null;
  loading: boolean;
  error: string;
};

export function usePreviewFile(url: string): PreviewFileState {
  const { fetchDocument } = useFetchDocument();
  const { data, error, isLoading } = useQuery({
    queryKey: DocumentPreviewKeys.file(url),
    queryFn: async () => {
      const response = await fetchDocument(url);
      const businessError = getPreviewBusinessError(response.data);
      if (businessError) throw new Error(businessError);
      return response.data as ArrayBuffer;
    },
    enabled: Boolean(url),
    retry: false,
    gcTime: 0,
    refetchOnWindowFocus: false,
  });

  return {
    data: data ?? null,
    loading: isLoading,
    error:
      error instanceof Error
        ? error.message
        : error
          ? 'Failed to load document preview'
          : '',
  };
}
