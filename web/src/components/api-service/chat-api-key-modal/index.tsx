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

import CopyToClipboard from '@/components/copy-to-clipboard';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { useTranslate } from '@/hooks/common-hooks';
import { useSystemConfig } from '@/hooks/use-system-request';
import { IModalProps } from '@/interfaces/common';
import { formatDate } from '@/utils/date';
import { Trash2 } from 'lucide-react';
import { useOperateApiKey } from '../hooks';

const ChatApiKeyModal = ({
  dialogId,
  hideModal,
  idKey,
}: IModalProps<any> & { dialogId?: string; idKey: string }) => {
  const {
    createToken,
    removeToken,
    tokenList,
    createdToken,
    listLoading,
    creatingLoading,
  } = useOperateApiKey(idKey, dialogId);
  const { t } = useTranslate('chat');
  const { config } = useSystemConfig();

  return (
    <>
      <Dialog open onOpenChange={hideModal}>
        <DialogContent className="max-w-[50vw] max-h-[calc(100vh-8rem)] flex flex-col">
          <DialogHeader>
            <DialogTitle>{t('apiKey')}</DialogTitle>
          </DialogHeader>
          <div className="space-y-4 flex flex-col min-h-0">
            {createdToken && (
              <div className="flex items-start justify-between gap-2 rounded-xl border border-border-button bg-bg-card p-3">
                <div className="min-w-0">
                  <div className="text-sm text-text-secondary">
                    {t('apiKey')}
                  </div>
                  <div className="break-all font-medium">{createdToken}</div>
                  <div className="text-xs text-text-secondary">
                    {t('createdTokenTip')}
                  </div>
                </div>
                <CopyToClipboard text={createdToken} />
              </div>
            )}
            {listLoading ? (
              <div className="flex justify-center py-8">Loading...</div>
            ) : (
              <Table rootClassName="min-h-0 shrink">
                <TableHeader>
                  <TableRow>
                    <TableHead>Token</TableHead>
                    <TableHead>{t('created')}</TableHead>
                    <TableHead>{t('action')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {tokenList?.map((tokenItem) => (
                    <TableRow key={tokenItem.key_id}>
                      <TableCell className="font-medium break-all">
                        {tokenItem.token}
                      </TableCell>
                      <TableCell>{formatDate(tokenItem.create_time)}</TableCell>
                      <TableCell>
                        <div className="flex items-center gap-2">
                          <Button
                            variant="delete"
                            size="icon"
                            onClick={() => removeToken(tokenItem.key_id)}
                          >
                            <Trash2 className="h-4 w-4" />
                          </Button>
                        </div>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
            <Button
              className="w-fit shrink-0"
              onClick={createToken}
              loading={creatingLoading}
              disabled={tokenList?.length >= (config?.apiKeyMaxCount ?? 16)}
            >
              {t('createNewKey')}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </>
  );
};

export default ChatApiKeyModal;
