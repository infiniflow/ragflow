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

import api from '@/utils/api';
import request, { drop, post } from '@/utils/request';
import { useQuery } from '@tanstack/react-query';
import { useDebounce } from 'ahooks';

export const LocalSourceKeys = {
  capabilities: ['capabilities'] as const,
  detail: (datasetId: string) => ['local-source', datasetId] as const,
  preview: (params: {
    path: string;
    recursive: boolean;
    import_mode: 'copy' | 'reference';
    ignore?: string[];
    dataset_id?: string;
  }) => ['local-source', 'preview', params] as const,
};

export interface ICapabilities {
  local_file_source: boolean;
  // True only for the desktop build: the settings page offers the working
  // directory there, and the endpoint behind it exists only there.
  desktop: boolean;
}

export interface LocalSourceProgress {
  phase: string;
  percent: number;
  percent_known: boolean;
  eta_seconds: number;
  eta_status: string;
  done_items: number;
  total_items: number;
  done_bytes: number;
  total_bytes: number;
  added: number;
  updated: number;
  skipped: number;
  failed: number;
  waiting_on: string[];
  running: boolean;
  updated_at: number;
  error_message?: string;
}

export interface LocalSourceSkipExample {
  rel: string;
  reason_code: string;
  reason: string;
  size: number;
}

export interface LocalSourceInfo {
  connector_id: string;
  root: string;
  root_identity: string;
  import_mode: 'copy' | 'reference';
  status: string;
  source_state: string;
  scan_interval_minutes: number;
  recursive: boolean;
  ignore: string[];
  path_exists: boolean;
  watcher_degraded?: boolean;
  watcher_degraded_reason?: string;
  skipped_total: number;
  skipped_by_reason: Record<string, number>;
  skipped_examples: LocalSourceSkipExample[];
  progress: LocalSourceProgress;
}

export interface LocalSourcePreview {
  root: string;
  recursive: boolean;
  file_count: number;
  total_bytes: number;
  format_breakdown: Array<{ ext: string; files: number; bytes: number }>;
  skipped_by_reason: Record<string, number>;
  ignored_files: number;
  hidden_files: number;
  top_directories: Array<{ path: string; files: number; bytes: number }>;
  truncated: boolean;
  warnings: string[];
  ignore: string[];
  removed_indexed_count?: number;
  removed_indexed_examples?: string[];
  removal_estimate_unavailable?: boolean;
}

export interface LocalFolderAttachOptions {
  recursive?: boolean;
  import_mode?: 'copy' | 'reference';
  ignore?: string[];
  scan_interval_minutes?: number;
  auto_parse?: boolean;
}

// umi-request resolves HTTP 200 responses even when the business code != 0.
// Throwing here makes failed attaches/updates visible to callers instead of
// silently leaving an unbound dataset behind.
async function ensureBusinessOk<T>(promise: Promise<any>): Promise<T> {
  const res = await promise;
  const body = res?.data ?? res;
  if (body && typeof body.code === 'number' && body.code !== 0) {
    throw Object.assign(new Error(body.message || 'request failed'), {
      info: body,
    });
  }
  return (body?.data ?? body) as T;
}

// The desktop binary answers true, the deployed one answers false, and a
// missing endpoint (an older server) answers nothing. One frontend bundle serves
// both, so the option is gated by this probe instead of by a second build — the
// server UI can never show it, because its own backend says no.
const DEV_FORCE_LOCAL_FILE_SOURCE =
  import.meta.env.DEV && import.meta.env.VITE_LOCAL_FILE_SOURCE === '1';

export const useCapabilities = () => {
  const { data } = useQuery<ICapabilities>({
    queryKey: LocalSourceKeys.capabilities,
    staleTime: Infinity,
    queryFn: async () => {
      const { data } = await request.get(api.getCapabilities);
      return (data?.data ?? {
        local_file_source: false,
        desktop: false,
      }) as ICapabilities;
    },
  });

  const capabilities: ICapabilities = {
    local_file_source:
      DEV_FORCE_LOCAL_FILE_SOURCE || Boolean(data?.local_file_source),
    desktop: Boolean(data?.desktop),
  };
  return { capabilities };
};

export const attachLocalFolderSource = (
  datasetId: string,
  path: string,
  options?: LocalFolderAttachOptions,
) =>
  ensureBusinessOk(
    post(api.localFolderSource(datasetId), {
      path,
      recursive: options?.recursive ?? true,
      import_mode: options?.import_mode ?? 'reference',
      ...(options?.ignore ? { ignore: options.ignore } : {}),
      ...(options?.scan_interval_minutes
        ? { scan_interval_minutes: options.scan_interval_minutes }
        : {}),
      ...(typeof options?.auto_parse === 'boolean'
        ? { auto_parse: options.auto_parse }
        : {}),
    }),
  );

export const fetchLocalFolderSource = async (
  datasetId: string,
): Promise<LocalSourceInfo | null> => {
  try {
    const { data } = await request.get(api.localFolderSource(datasetId));
    if (data?.code === 0 && data.data) {
      return data.data as LocalSourceInfo;
    }
    return null;
  } catch {
    return null;
  }
};

export const useLocalFolderSource = (datasetId: string | undefined) => {
  return useQuery<LocalSourceInfo | null>({
    queryKey: LocalSourceKeys.detail(datasetId ?? ''),
    enabled: Boolean(datasetId),
    queryFn: () => fetchLocalFolderSource(datasetId!),
    refetchInterval: (query) => {
      const running = query.state.data?.progress?.running;
      return running ? 2500 : 15000;
    },
  });
};

export const scanLocalFolderSource = (datasetId: string) =>
  ensureBusinessOk(post(api.scanLocalFolderSource(datasetId), {}));

export const removeLocalFolderSource = (datasetId: string) =>
  ensureBusinessOk(drop(api.localFolderSource(datasetId)));

export const rebuildLocalFolderSource = (datasetId: string, path?: string) =>
  ensureBusinessOk(
    post(api.rebuildLocalFolderSource(datasetId), path ? { path } : {}),
  );

export const updateLocalFolderSource = (
  datasetId: string,
  body: {
    recursive?: boolean;
    ignore?: string[];
    scan_interval_minutes?: number;
    auto_parse?: boolean;
    confirm_remove?: boolean;
  },
) =>
  ensureBusinessOk(
    request.put(api.localFolderSource(datasetId), { data: body }),
  );

export const previewLocalFolderSource = async (body: {
  path: string;
  recursive?: boolean;
  import_mode?: 'copy' | 'reference';
  ignore?: string[];
  dataset_id?: string;
}): Promise<LocalSourcePreview> => {
  const data = await ensureBusinessOk<{
    preview: LocalSourcePreview;
    removed_indexed_count?: number;
    removed_indexed_examples?: string[];
    removal_estimate_unavailable?: boolean;
  }>(post(api.previewLocalFolderSource, body));
  if (data.removal_estimate_unavailable) {
    return { ...data.preview, removal_estimate_unavailable: true };
  }
  if (data.removed_indexed_count !== undefined) {
    return {
      ...data.preview,
      removed_indexed_count: data.removed_indexed_count,
      removed_indexed_examples: data.removed_indexed_examples,
    };
  }
  return data.preview;
};

// useLocalFolderSourcePreview debounces path/ignore edits and caches results in
// TanStack Query so fast typing never floods the host with directory walks.
export const useLocalFolderSourcePreview = (params: {
  path?: string;
  enabled: boolean;
  recursive?: boolean;
  import_mode?: 'copy' | 'reference';
  ignoreText?: string;
  datasetId?: string;
}) => {
  const rawPath = params.path?.trim() ?? '';
  const path = useDebounce(rawPath, { wait: 350 });
  const ignoreText = useDebounce(params.ignoreText ?? '', { wait: 350 });
  const recursive = params.recursive ?? true;
  const importMode = params.import_mode ?? 'reference';

  const parsedIgnore = ignoreText
    .split(/[,\n]/)
    .map((s) => s.trim())
    .filter(Boolean);
  const ignore = parsedIgnore.length > 0 ? parsedIgnore : undefined;

  const queryParams: {
    path: string;
    recursive: boolean;
    import_mode: 'copy' | 'reference';
    ignore?: string[];
    dataset_id?: string;
  } = {
    path,
    recursive,
    import_mode: importMode,
    ...(ignore ? { ignore } : {}),
    ...(params.datasetId ? { dataset_id: params.datasetId } : {}),
  };

  const query = useQuery<LocalSourcePreview>({
    queryKey: LocalSourceKeys.preview(queryParams),
    enabled: params.enabled && Boolean(path),
    staleTime: 30_000,
    queryFn: () =>
      previewLocalFolderSource({
        path,
        recursive,
        import_mode: importMode,
        ignore,
        dataset_id: params.datasetId,
      }),
  });

  const errorObj = query.error as
    | { info?: { message?: string }; message?: string }
    | null
    | undefined;
  const errorMessage = query.error
    ? errorObj?.info?.message || errorObj?.message || ''
    : '';

  return {
    preview: query.data ?? null,
    previewLoading: query.isFetching,
    previewError: errorMessage,
  };
};

// Picking a folder needs a native dialog, and only the process that owns the
// disk can open one. Three paths, in order:
//   1. a desktop shell bridge, when one is injected;
//   2. the sidecar's own dialog endpoint — the page is served by that process,
//      so a same-origin request can open the dialog on the host;
//   3. the page's own browser over /system/browse-folders, when that process
//      has no desktop to draw a dialog on.
export interface PickLocalFolderResult {
  path?: string;
  unavailable?: boolean;
}

export const pickLocalFolder = async (): Promise<PickLocalFolderResult> => {
  const bridge = (
    window as unknown as {
      ragflowDesktop?: { pickFolder?: () => Promise<string> | string };
    }
  ).ragflowDesktop;

  if (bridge?.pickFolder) {
    const picked = await bridge.pickFolder();
    const path = typeof picked === 'string' ? picked.trim() : '';
    return path ? { path } : {};
  }

  const { data } = await post(api.pickFolder, {});
  const payload = data?.data ?? {};
  if (payload.unavailable) {
    return { unavailable: true };
  }
  if (payload.cancelled) {
    return {};
  }
  const path = typeof payload.path === 'string' ? payload.path.trim() : '';
  return path ? { path } : {};
};

export interface FolderEntry {
  name: string;
  path: string;
}

export interface FolderListing {
  path: string;
  parent: string;
  folders: FolderEntry[];
  roots: FolderEntry[];
}

export const browseFolders = async (
  path: string,
  includeHidden = false,
): Promise<FolderListing> => {
  const params = includeHidden ? { path, include_hidden: '1' } : { path };
  const { data } = await request.get(api.browseFolders, { params });
  const payload = data?.data ?? {};
  return {
    path: payload.path ?? '',
    parent: payload.parent ?? '',
    folders: payload.folders ?? [],
    roots: payload.roots ?? [],
  };
};
