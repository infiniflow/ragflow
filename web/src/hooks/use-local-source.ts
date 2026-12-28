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

export interface ICapabilities {
  local_file_source: boolean;
  // True only for the desktop build: the settings page offers the working
  // directory there, and the endpoint behind it exists only there.
  desktop: boolean;
}

// The desktop binary answers true, the deployed one answers false, and a
// missing endpoint (an older server) answers nothing. One frontend bundle serves
// both, so the option is gated by this probe instead of by a second build — the
// server UI can never show it, because its own backend says no.
//
// VITE_LOCAL_FILE_SOURCE=1 lets a dev server preview the desktop-only option
// without building a desktop binary. It is a Vite development flag, so a
// production build ignores it entirely.
const DEV_FORCE_LOCAL_FILE_SOURCE =
  import.meta.env.DEV && import.meta.env.VITE_LOCAL_FILE_SOURCE === '1';

export const useCapabilities = () => {
  const { data } = useQuery<ICapabilities>({
    queryKey: ['capabilities'],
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

// Named helpers, not the umi-request instance: the instance's post(url, options)
// takes a request-options object, so a plain body passed there is dropped and the
// server sees an empty request ("invalid request body: EOF").
export const attachLocalFolderSource = (
  datasetId: string,
  path: string,
  options?: { recursive?: boolean; import_mode?: 'copy' | 'reference' },
) =>
  post(api.localFolderSource(datasetId), {
    path,
    recursive: options?.recursive ?? true,
    import_mode: options?.import_mode ?? 'reference',
  });

export const scanLocalFolderSource = (datasetId: string) =>
  post(api.scanLocalFolderSource(datasetId), {});

export const removeLocalFolderSource = (datasetId: string) =>
  drop(api.localFolderSource(datasetId));

// Picking a folder needs a native dialog, and only the process that owns the
// disk can open one. Three paths, in order:
//
//   1. a desktop shell bridge, when one is injected;
//   2. the sidecar's own dialog endpoint — the page is served by that process,
//      so a same-origin request can open the dialog on the host;
//   3. the page's own browser over /system/browse-folders, when that process
//      has no desktop to draw a dialog on (a sidecar started from a shell on a
//      service window station, or a headless host).
//
// The sidecar says which case it is, so the caller never has to guess: an empty
// result means the user closed the dialog, `unavailable` means switch to (3).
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

// browseFolders walks the host's directories through the sidecar. It is the
// window-free counterpart of the native dialog: the same process, the same
// filesystem, one level at a time.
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
