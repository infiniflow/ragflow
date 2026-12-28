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

import { Collapse } from '@/components/collapse';
import CopyToClipboard from '@/components/copy-to-clipboard';
import { IModelInputSnapshot } from '@/interfaces/database/agent';
import { useTranslation } from 'react-i18next';
import JsonView from 'react18-json-view';
import styles from './model-inputs.module.css';

/** Displays captured attempts without rerunning or reconstructing model inputs. */
export function ModelInputs({ snapshot }: { snapshot?: IModelInputSnapshot }) {
  const { t } = useTranslation();
  return (
    <Collapse title={t('flow.modelInputs')}>
      {snapshot ? (
        <div className="space-y-2">
          <div className="flex items-center justify-between gap-3">
            <p className="text-sm text-text-secondary">
              {t('flow.modelInputSummary', {
                count: snapshot.calls.length,
                omittedCount: snapshot.omitted_count,
              })}
            </p>
            <CopyToClipboard
              text={JSON.stringify(snapshot, null, 2)}
              aria-label={t('common.copy')}
            />
          </div>
          {snapshot.calls.length === 0 && snapshot.omitted_count === 0 && (
            <p className="text-sm text-text-secondary">
              {t('flow.noModelInputs')}
            </p>
          )}
          <JsonView
            src={snapshot}
            displaySize
            collapseStringsAfterLength={100000000000}
            className={`${styles.modelInputs} max-h-[400px] overflow-auto break-words bg-bg-card p-2`}
          />
        </div>
      ) : (
        <p className="text-sm text-text-secondary">
          {t('flow.modelInputsUnavailable')}
        </p>
      )}
    </Collapse>
  );
}
