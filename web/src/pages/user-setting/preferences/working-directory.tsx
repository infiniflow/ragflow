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

import { FolderBrowserDialog } from '@/components/folder-browser-dialog';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import message from '@/components/ui/message';
import { useDesktopSettings } from '@/hooks/use-desktop-settings';
import { pickLocalFolder } from '@/hooks/use-local-source';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { AccountField } from '../components/account-field';

const errorMessage = (error: unknown): string => {
  const typed = error as { info?: { message?: string }; message?: string };
  return typed?.info?.message || typed?.message || '';
};

/**
 * Working directory: where the desktop build keeps its database, object store
 * and logs. It is a start-up decision, so saving only records the choice — the
 * running process keeps using the directory it opened, and the note says so.
 */
export function WorkingDirectoryField() {
  const { t } = useTranslation('translation', { keyPrefix: 'setting' });
  const { t: tDefault } = useTranslation();
  const { settings, save, saving } = useDesktopSettings();

  const runningDir = settings?.data_dir ?? '';
  const settingsSavedDir = (settings?.saved_data_dir ?? '').trim();
  // What the next start will use: the persisted choice when one exists, else
  // the directory this process started with.
  const configuredDir = settingsSavedDir || runningDir;
  // null means "show what the next start uses"; the first edit starts a draft.
  // Deriving it during render keeps the field in step with the async load
  // without a setState-in-effect.
  const [draft, setDraft] = useState<string | null>(null);
  const [savedPath, setSavedPath] = useState('');
  const [browserOpen, setBrowserOpen] = useState(false);
  const persistedDir = savedPath || configuredDir;
  const value = draft ?? persistedDir;

  // Compare against what is persisted, not against the running directory:
  // after saving another path, choosing the running directory again is a real
  // change and must be saveable.
  const dirty = value.trim() !== '' && value.trim() !== persistedDir;

  const handlePick = async () => {
    try {
      const picked = await pickLocalFolder();
      if (picked.unavailable) {
        // The sidecar has no desktop to draw the native dialog on (an ssh
        // login, a service, a headless host): browse the same filesystem in
        // the page instead.
        setBrowserOpen(true);
        return;
      }
      if (picked.path) {
        setDraft(picked.path);
      }
    } catch {
      message.error(tDefault('knowledgeList.pickFolderUnavailable'));
    }
  };

  const handleSave = async () => {
    try {
      const saved = await save(value.trim());
      setSavedPath(saved.data_dir);
      message.success(t('workingDirectorySaved'));
    } catch (error) {
      message.error(errorMessage(error) || t('workingDirectorySaveFailed'));
    }
  };

  return (
    <AccountField
      label={t('workingDirectory')}
      controlId="preferences-working-directory"
    >
      <div className="flex flex-wrap items-center gap-2">
        <Input
          id="preferences-working-directory"
          value={value}
          spellCheck={false}
          autoComplete="off"
          className="min-w-0 flex-1 font-mono text-xs"
          onChange={(event) => setDraft(event.target.value)}
        />
        <Button type="button" variant="outline" onClick={handlePick}>
          {t('workingDirectoryPick')}
        </Button>
        <Button type="button" disabled={!dirty || saving} onClick={handleSave}>
          {t('workingDirectorySave')}
        </Button>
      </div>

      <p className="mt-2 text-xs text-text-secondary">
        {t('workingDirectoryDescription')}
      </p>
      <p className="mt-1 text-xs text-text-secondary">
        {t('workingDirectoryNoMigration')}
      </p>
      {persistedDir && persistedDir !== runningDir && (
        <p className="mt-2 text-xs text-state-success">
          {t('workingDirectoryRestart')}
        </p>
      )}
      {browserOpen && (
        <FolderBrowserDialog
          includeHidden
          onClose={() => setBrowserOpen(false)}
          onSelect={(path) => {
            setDraft(path);
            setBrowserOpen(false);
          }}
        />
      )}
    </AccountField>
  );
}
