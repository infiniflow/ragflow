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

import { MessageType } from '@/constants/chat';
import ChatModeFallbackNotice from '@/ee/components/chat-mode-fallback-notice';
import { IRegenerateMessage, IRemoveMessageById } from '@/hooks/logic-hooks';
import {
  IMessage,
  IReference,
  IReferenceChunk,
  UploadResponseDataType,
} from '@/interfaces/database/chat';
import { cn } from '@/lib/utils';
import classNames from 'classnames';
import { isEmpty } from 'lodash';
import { ArrowUp, X } from 'lucide-react';
import {
  type ChangeEvent,
  type KeyboardEvent,
  memo,
  useCallback,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { useTranslation } from 'react-i18next';
import { DocumentDownloadButton } from '../document-download-button';
import { LoadingDots } from '../loading-dots';
import MarkdownContent from '../markdown-content';
import { KnowledgeLayerReceipt } from '../next-message-item/knowledge-layer-receipt';
import { ReferenceImageList } from '../next-message-item/reference-image-list';
import { UploadedMessageFiles } from '../next-message-item/uploaded-message-files';
import { RAGFlowAvatar } from '../ragflow-avatar';
import SvgIcon from '../svg-icon';
import { Button } from '../ui/button';
import { Textarea } from '../ui/textarea';
import { AssistantGroupButton, UserGroupButton } from './group-button';
import styles from './index.module.less';
import { TurnUsage } from './turn-usage';

interface IProps extends Partial<IRemoveMessageById>, IRegenerateMessage {
  processView?: ReactNode;
  footerView?: ReactNode;
  item: IMessage;
  reference: IReference;
  loading?: boolean;
  sendLoading?: boolean;
  deleteDisabled?: boolean;
  visibleAvatar?: boolean;
  nickname?: string;
  avatar?: string;
  avatarDialog?: string | null;
  clickDocumentButton?: (documentId: string, chunk: IReferenceChunk) => void;
  index: number;
  showLikeButton?: boolean;
  showLoudspeaker?: boolean;
  isLast?: boolean;
  highlighted?: boolean;
}

const MessageItem = ({
  processView,
  footerView,
  item,
  reference,
  loading = false,
  avatar,
  avatarDialog,
  sendLoading = false,
  deleteDisabled = false,
  clickDocumentButton,
  index,
  removeMessageById,
  regenerateMessage,
  showLikeButton = true,
  showLoudspeaker = true,
  visibleAvatar = true,
  nickname,
  isLast = false,
  highlighted = false,
}: IProps) => {
  const { t } = useTranslation();
  const isAssistant = item.role === MessageType.Assistant;
  const isUser = item.role === MessageType.User;
  const [isEditing, setIsEditing] = useState(false);
  const [editDraft, setEditDraft] = useState('');
  const editTextareaRef = useRef<HTMLTextAreaElement>(null);
  const editButtonRef = useRef<HTMLButtonElement>(null);

  const uploadedFiles = useMemo(() => {
    return item.files ?? [];
  }, [item.files]);

  const documentDownloadInfos = useMemo(
    () => item.downloads ?? [],
    [item.downloads],
  );
  const messageContent = item.content;

  const handleRegenerateMessage = useCallback(() => {
    regenerateMessage?.(item);
  }, [regenerateMessage, item]);

  const handleStartEdit = useCallback(() => {
    if (sendLoading || !regenerateMessage) return;
    setEditDraft(messageContent);
    setIsEditing(true);
    requestAnimationFrame(() => {
      const textarea = editTextareaRef.current;
      if (textarea) {
        textarea.focus();
        const len = textarea.value.length;
        textarea.setSelectionRange(len, len);
      }
    });
  }, [messageContent, regenerateMessage, sendLoading]);

  const handleCancelEdit = useCallback(() => {
    setIsEditing(false);
    requestAnimationFrame(() => {
      editButtonRef.current?.focus();
    });
  }, []);

  const handleEditDraftChange = useCallback(
    (event: ChangeEvent<HTMLTextAreaElement>) => {
      setEditDraft(event.target.value);
    },
    [],
  );

  const handleSubmitEdit = useCallback(() => {
    const trimmed = editDraft.trim();
    if (!trimmed || sendLoading || !regenerateMessage) return;
    setIsEditing(false);
    regenerateMessage({ ...item, content: trimmed });
  }, [editDraft, item, regenerateMessage, sendLoading]);

  const handleEditKeyDown = useCallback(
    (event: KeyboardEvent<HTMLTextAreaElement>) => {
      if (event.nativeEvent.isComposing || event.keyCode === 229) return;
      if (event.key === 'Escape') {
        event.preventDefault();
        handleCancelEdit();
        return;
      }
      if (event.key === 'Enter' && !event.shiftKey) {
        event.preventDefault();
        handleSubmitEdit();
      }
    },
    [handleCancelEdit, handleSubmitEdit],
  );

  const showFallbackLoadingDots =
    sendLoading &&
    isLast &&
    isEmpty(messageContent) &&
    !processView &&
    !footerView;

  const showAnswerBody = Boolean(messageContent) || showFallbackLoadingDots;

  return (
    <div
      data-message-id={item.id}
      data-message-role={item.role}
      className={classNames(styles.messageItem, {
        [styles.messageItemLeft]: isAssistant,
        [styles.messageItemRight]: isUser,
      })}
    >
      <section
        className={classNames(styles.messageItemSection, {
          [styles.messageItemSectionLeft]: isAssistant,
          [styles.messageItemSectionRight]: isUser,
        })}
      >
        <div
          className={classNames(styles.messageItemContent, 'group', {
            [styles.messageItemContentReverse]: isUser,
            'w-full': isUser && isEditing,
          })}
        >
          {visibleAvatar &&
            (isUser ? (
              <RAGFlowAvatar
                className="size-7 shrink-0"
                avatar={avatar ?? '/logo.svg'}
                isPerson
                name={nickname}
              />
            ) : avatarDialog ? (
              <RAGFlowAvatar
                className="size-7 shrink-0"
                avatar={avatarDialog}
                isPerson
              />
            ) : (
              <SvgIcon
                name={'assistant'}
                width={'100%'}
                className={cn('size-7 shrink-0 fill-current')}
              ></SvgIcon>
            ))}

          <section
            className={cn(
              'flex min-w-0 flex-1 flex-col gap-1.5',
              isUser ? 'items-end' : 'items-stretch',
            )}
          >
            {isAssistant && (
              <ChatModeFallbackNotice fallback={item.mode_fallback} />
            )}
            {processView}

            {isUser && isEditing ? (
              <div
                data-testid="user-message-editor"
                className="flex w-full max-w-[600px] flex-col gap-2 rounded-[13px] border border-accent-primary/60 bg-bg-base px-3 py-2 shadow-sm"
              >
                <Textarea
                  ref={editTextareaRef}
                  data-testid="user-message-edit-textarea"
                  value={editDraft}
                  onChange={handleEditDraftChange}
                  onKeyDown={handleEditKeyDown}
                  resize="none"
                  autoSize={{ minRows: 1, maxRows: 8 }}
                  aria-label={t('chat.turn.editMessage')}
                  className="min-h-6 w-full !overflow-y-auto !border-transparent !bg-transparent p-0 text-[13px] leading-[1.6] text-text-primary !shadow-none !outline-none focus-visible:!ring-0"
                />
                <div className="flex items-center justify-between gap-2 pt-0.5">
                  <span className="text-[11px] text-text-disabled select-none">
                    {t('chat.turn.editMessageHint')}
                  </span>
                  <div className="flex items-center gap-1">
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      onClick={handleCancelEdit}
                      aria-label={t('common.cancel')}
                      data-testid="user-message-edit-cancel"
                    >
                      <X className="size-3.5" />
                    </Button>
                    <Button
                      type="button"
                      size="icon-sm"
                      className="rounded-full"
                      onClick={handleSubmitEdit}
                      disabled={!editDraft.trim() || sendLoading}
                      aria-label={t('chat.send')}
                      data-testid="user-message-edit-submit"
                    >
                      <ArrowUp className="size-3.5" />
                    </Button>
                  </div>
                </div>
              </div>
            ) : (
              showAnswerBody && (
                <div
                  className={cn(
                    isAssistant ? styles.messageText : styles.messageUserText,
                    isAssistant &&
                      loading &&
                      'motion-safe:animate-chat-status-in',
                    !isAssistant &&
                      'rounded-[13px] rounded-tr-[4px] bg-bg-chat-user px-3 py-2 text-left',
                    !isAssistant &&
                      highlighted &&
                      'ring-1 ring-accent-primary/40 motion-safe:animate-chat-highlight-flash',
                  )}
                >
                  {showFallbackLoadingDots ? (
                    <LoadingDots className="text-text-secondary" />
                  ) : (
                    <MarkdownContent
                      structured={item.turn_view_version === 1}
                      loading={loading}
                      content={messageContent}
                      reference={reference}
                      clickDocumentButton={clickDocumentButton}
                      disableMath={isUser}
                      hideLoadingDots={Boolean(footerView)}
                    ></MarkdownContent>
                  )}
                </div>
              )
            )}

            {isAssistant && (
              <ReferenceImageList
                referenceChunks={reference.chunks}
                messageContent={messageContent}
              ></ReferenceImageList>
            )}
            {/* The knowledge layer's receipt travels with the answer it
                explains, so it is rendered only when this turn read one —
                absent means the layer was not used, never "nothing found". */}
            {isAssistant && reference.ontology && (
              <KnowledgeLayerReceipt receipt={reference.ontology} />
            )}

            {isUser &&
              Array.isArray(uploadedFiles) &&
              uploadedFiles.length > 0 && (
                <UploadedMessageFiles
                  files={uploadedFiles as UploadResponseDataType[]}
                ></UploadedMessageFiles>
              )}

            {documentDownloadInfos.length > 0 && (
              <div className="mt-2 space-y-3">
                {documentDownloadInfos.map((downloadInfo, downloadIndex) => (
                  <div key={`${downloadInfo.filename}-${downloadIndex}`}>
                    {downloadIndex > 0 && (
                      <div className="my-4 h-px bg-border-default" />
                    )}
                    <DocumentDownloadButton downloadInfo={downloadInfo} />
                  </div>
                ))}
              </div>
            )}

            {footerView}

            {isAssistant
              ? (index !== 0 || item.usage) && (
                  <div
                    className={cn(
                      'mt-0.5 flex flex-wrap items-center gap-x-3 gap-y-1 transition-opacity duration-150',
                      !isLast &&
                        'opacity-0 group-hover:opacity-100 group-focus-within:opacity-100',
                    )}
                  >
                    {index !== 0 && !loading && (
                      <AssistantGroupButton
                        messageId={item.id}
                        content={messageContent}
                        showLikeButton={showLikeButton}
                        audioBinary={item.audio_binary}
                        showLoudspeaker={showLoudspeaker}
                      ></AssistantGroupButton>
                    )}
                    <TurnUsage
                      usage={item.usage}
                      elapsedMs={item.elapsed_ms}
                    ></TurnUsage>
                  </div>
                )
              : !isEditing && (
                  <div
                    className={cn(
                      'mt-0.5 flex justify-end transition-opacity duration-150',
                      !isLast &&
                        'opacity-0 group-hover:opacity-100 group-focus-within:opacity-100',
                    )}
                  >
                    <UserGroupButton
                      content={messageContent}
                      messageId={item.id}
                      removeMessageById={removeMessageById}
                      onEdit={regenerateMessage ? handleStartEdit : undefined}
                      editButtonRef={editButtonRef}
                      regenerateMessage={
                        regenerateMessage && handleRegenerateMessage
                      }
                      sendLoading={sendLoading}
                      deleteDisabled={deleteDisabled}
                    ></UserGroupButton>
                  </div>
                )}
          </section>
        </div>
      </section>
    </div>
  );
};

export default memo(MessageItem);
