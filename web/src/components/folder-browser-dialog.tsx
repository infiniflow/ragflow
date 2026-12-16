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

import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  browseFolders,
  FolderEntry,
  FolderListing,
} from '@/hooks/use-local-source';
import { ArrowUp, Folder } from 'lucide-react';
import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';

interface FolderBrowserDialogProps {
  onClose: () => void;
  onSelect: (path: string) => void;
  // Show dot-directories too. Choosing a working directory needs this: the
  // default one is ~/.ragflow, which a hidden-folder filter would hide.
  includeHidden?: boolean;
}

function failureMessage(err: unknown) {
  return err instanceof Error ? err.message : String(err);
}

// The window-free folder chooser: it walks the directories the sidecar can read
// instead of asking the desktop for a native dialog. Both exist because the
// dialog can only be drawn from a session that owns a desktop, while the
// sidecar is often started from a shell that has none (an ssh login, a service
// window station) — there the dialog is impossible and this is the only way to
// reach a folder.
//
// Mounted only while it is open, so mounting is the moment to read the first
// listing.
export function FolderBrowserDialog({
  onClose,
  onSelect,
  includeHidden = false,
}: FolderBrowserDialogProps) {
  const { t } = useTranslation();
  const [listing, setListing] = useState<FolderListing>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  useEffect(() => {
    let cancelled = false;
    browseFolders('', includeHidden)
      .then((next) => {
        if (!cancelled) {
          setListing(next);
          setLoading(false);
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setError(failureMessage(err));
          setLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [includeHidden]);

  const navigate = useCallback(
    async (path: string) => {
      setLoading(true);
      setError('');
      try {
        setListing(await browseFolders(path, includeHidden));
      } catch (err) {
        setError(failureMessage(err));
      } finally {
        setLoading(false);
      }
    },
    [includeHidden],
  );

  const path = listing?.path ?? '';
  // No directory entered yet means the browser is showing its volumes.
  const rows: FolderEntry[] = path
    ? (listing?.folders ?? [])
    : (listing?.roots ?? []);

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-[520px]">
        <DialogHeader>
          <DialogTitle>{t('knowledgeList.folderBrowserTitle')}</DialogTitle>
          <DialogDescription>
            {t('knowledgeList.folderBrowserHint')}
          </DialogDescription>
        </DialogHeader>

        <div className="flex items-center gap-2">
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={!path || loading}
            onClick={() => void navigate(path ? (listing?.parent ?? '') : '')}
          >
            <ArrowUp className="size-4" />
            {t('knowledgeList.folderBrowserUp')}
          </Button>
          <span className="truncate text-sm text-text-secondary">
            {path || t('knowledgeList.folderBrowserRoots')}
          </span>
        </div>

        <div className="h-[280px] overflow-y-auto rounded-md border p-1">
          {loading && (
            <p className="p-3 text-sm text-text-secondary">
              {t('knowledgeList.folderBrowserLoading')}
            </p>
          )}
          {!loading && error && (
            <p className="p-3 text-sm text-state-error">
              {t('knowledgeList.folderBrowserFailed')}
            </p>
          )}
          {!loading && !error && rows.length === 0 && (
            <p className="p-3 text-sm text-text-secondary">
              {t('knowledgeList.folderBrowserEmpty')}
            </p>
          )}
          {!loading &&
            !error &&
            rows.map((entry) => (
              <button
                key={entry.path}
                type="button"
                className="flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-sm hover:bg-bg-card"
                onClick={() => void navigate(entry.path)}
              >
                <Folder className="size-4 shrink-0" />
                <span className="truncate">{entry.name}</span>
              </button>
            ))}
        </div>

        {error && <p className="text-xs break-all text-state-error">{error}</p>}

        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button type="button" disabled={!path} onClick={() => onSelect(path)}>
            {t('knowledgeList.folderBrowserSelect')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
