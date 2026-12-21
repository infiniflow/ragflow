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

import { FileUploadProps } from '@/components/file-upload';
import { NextMessageInput } from '@/components/message-input/next';
import MarkdownContent from '@/components/next-markdown-content';
import MessageItem from '@/components/next-message-item';
import PdfSheet from '@/components/pdf-drawer';
import { useClickDrawer } from '@/components/pdf-drawer/hooks';
import { VirtualMessageList } from '@/components/virtual-message-list';
import { AgentSessionSource } from '@/constants/agent';
import { MessageType } from '@/constants/chat';
import { useCanSendAgentSession } from '@/ee/pages/agent/use-can-send-agent-session';
import { useUploadAgentFileWithProgress } from '@/hooks/use-agent-request';
import { useFetchUserInfo } from '@/hooks/use-user-setting-request';
import { IAgentLogResponse } from '@/interfaces/database/agent';
import DebugContent from '@/pages/agent/debug-content';
import { useAwaitComponentData } from '@/pages/agent/hooks/use-chat-logic';
import { BeginQuery } from '@/pages/agent/interface';
import { ParameterDialog } from '@/pages/agent/share/parameter-dialog';
import { buildMessageListWithUuid, buildReferenceObject } from '@/utils/chat';
import { useCallback, useEffect, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { useExploreUrlParams } from '../hooks/use-explore-url-params';
import { useSendSessionMessage } from '../hooks/use-send-session-message';
import { SessionParameterBar } from './session-parameter-bar';

interface SessionChatProps {
  session?: IAgentLogResponse;
}

interface SessionInputState {
  session?: IAgentLogResponse;
  sessionId?: string;
  isNew: boolean;
  isWaiting: boolean;
  canSend: boolean;
}

function isSessionInputDisabled({
  session,
  sessionId,
  isNew,
  isWaiting,
  canSend,
}: SessionInputState) {
  const isReadOnlySession =
    session?.id === sessionId &&
    (session?.source === AgentSessionSource.ChatChannel ||
      session?.source === AgentSessionSource.EmbedWeb);
  const isSessionDetailPending = Boolean(
    sessionId && !isNew && session?.id !== sessionId,
  );
  return isWaiting || !canSend || isReadOnlySession || isSessionDetailPending;
}

export function SessionChat({ session }: SessionChatProps) {
  const { t } = useTranslation();
  const { data: userInfo } = useFetchUserInfo();
  const { sessionId, isNew } = useExploreUrlParams();
  // The list holds a question typed in this view rather than messages loaded
  // from the session detail.
  const hasLocalQuestionRef = useRef(false);
  // The next session navigation lands on the session created for that
  // question, which must not drop it.
  const awaitingCreatedSessionRef = useRef(false);

  const sessionLoading = false;

  const {
    value,
    derivedMessages,
    virtualizer,
    messageContainerRef,
    sendLoading,
    handleInputChange,
    handlePressEnter,
    stopOutputMessage,
    sendFormMessage,
    canvasInfo,
    findReferenceByMessageId,
    appendUploadResponseList,
    removeFile,
    parameterDialogVisible,
    hideParameterDialog,
    handleParametersOk,
    openParameterDialog,
    beginInputs,
    beginParams,
    isBeginParamsMissing,
    isEmbedSession,
    setDerivedMessages,
    streamSessionId,
    requestedSessionId,
    reapplyStreamedAnswer,
  } = useSendSessionMessage(session);

  const { buildInputList, handleOk, isWaiting } = useAwaitComponentData({
    derivedMessages,
    sendFormMessage,
  });
  const canSend = useCanSendAgentSession(session, isNew === 'true');
  const inputDisabled = isSessionInputDisabled({
    session,
    sessionId,
    isNew: isNew === 'true',
    isWaiting,
    canSend,
  });
  // An in-flight stream only renders a loading state on the session it
  // belongs to, not on whichever session the user switched to. Before the
  // first SSE frame arrives the frame-carried session id is unknown, so
  // fall back to the session the request was sent to; only when neither
  // is known is the stream treated as belonging to the displayed session.
  const streamOwnerSessionId = streamSessionId ?? requestedSessionId;
  const isStreamingActiveSession =
    sendLoading &&
    (streamOwnerSessionId ? streamOwnerSessionId === sessionId : true);
  const hasActiveSession = Boolean(
    sessionId || isNew || hasLocalQuestionRef.current,
  );

  const { visible, hideModal, documentId, selectedChunk, clickDocumentButton } =
    useClickDrawer();

  // File upload
  const { uploadAgentFile, loading: isUploading } =
    useUploadAgentFileWithProgress();

  const handleUploadFile: NonNullable<FileUploadProps['onUpload']> =
    useCallback(
      async (files, options) => {
        const ret = await uploadAgentFile({ files, options });
        appendUploadResponseList(ret.data, files);
      },
      [appendUploadResponseList, uploadAgentFile],
    );

  // Selecting another session replaces the list with that session's detail.
  useEffect(() => {
    if (awaitingCreatedSessionRef.current) {
      awaitingCreatedSessionRef.current = false;
      return;
    }
    hasLocalQuestionRef.current = false;
  }, [sessionId, isNew]);

  // The session detail is fetched as soon as the created session is
  // selected, while its first turn is still running, so it cannot contain
  // the question and answer being streamed.
  useEffect(() => {
    if (hasLocalQuestionRef.current) {
      return;
    }
    if (sessionId && session?.id === sessionId && session?.message) {
      const messages = session.message.map((message) => ({
        ...message,
        role:
          message.role === 'assistant'
            ? MessageType.Assistant
            : MessageType.User,
      }));
      setDerivedMessages(buildMessageListWithUuid(messages));
    }
  }, [session?.id, session?.message, sessionId, setDerivedMessages]);

  // Hydrating persisted messages replaces the streamed view, and the
  // persisted list cannot contain the answer that is still being
  // generated. When a stream owned by this session is in flight, ask the
  // send-message hook to re-apply the streamed answer on top of the
  // hydrated history — its replay effect only re-runs when a new frame
  // arrives, which can take a long time or never happen (the stream may
  // have finished while another session was displayed).
  useEffect(() => {
    if (isStreamingActiveSession) {
      reapplyStreamedAnswer();
    }
  }, [
    session?.message,
    sessionId,
    isStreamingActiveSession,
    reapplyStreamedAnswer,
  ]);

  useEffect(() => {
    if (!sessionId && !isNew && !hasLocalQuestionRef.current && !sendLoading) {
      setDerivedMessages([]);
    }
  }, [sessionId, isNew, sendLoading, setDerivedMessages]);

  const handleSessionPressEnter = useCallback(async () => {
    if (!value.trim()) {
      return handlePressEnter();
    }
    hasLocalQuestionRef.current = true;
    awaitingCreatedSessionRef.current = true;
    const sent = await handlePressEnter();
    if (!sent) {
      awaitingCreatedSessionRef.current = false;
    }
    return sent;
  }, [handlePressEnter, value]);

  return (
    <>
      <section className="flex h-full min-h-0 flex-col gap-4">
        {!hasActiveSession && (
          <div className="flex-1 flex items-center justify-center text-text-secondary">
            {t('explore.noSessionSelected')}
          </div>
        )}

        {hasActiveSession && (
          <div
            ref={messageContainerRef}
            className="scrollbar-auto min-h-0 flex-1 overflow-auto p-5"
          >
            {sessionLoading ? (
              <div className="flex items-center justify-center h-full">
                Loading...
              </div>
            ) : derivedMessages.length === 0 ? (
              <div className="flex items-center justify-center h-full text-text-secondary">
                No messages in this session
              </div>
            ) : (
              <VirtualMessageList
                className="mx-auto w-full max-w-[clamp(780px,60%,1120px)]"
                items={derivedMessages}
                virtualizer={virtualizer}
                renderItem={(message, i) => {
                  const inputList = buildInputList(message);
                  const hasUserFillUpInputs =
                    message.role === MessageType.Assistant &&
                    inputList.length > 0;
                  const canSubmitInputs =
                    !isEmbedSession && derivedMessages.length - 1 === i;

                  return (
                    <MessageItem
                      loading={
                        message.role === MessageType.Assistant &&
                        isStreamingActiveSession &&
                        derivedMessages.length - 1 === i
                      }
                      item={message}
                      nickname={userInfo.nickname}
                      avatar={userInfo.avatar}
                      avatarDialog={canvasInfo?.avatar || ''}
                      reference={
                        findReferenceByMessageId(message.id) ||
                        buildReferenceObject(message.reference)
                      }
                      clickDocumentButton={clickDocumentButton}
                      index={i}
                      showLikeButton={false}
                      sendLoading={isStreamingActiveSession}
                      showLog={false}
                    >
                      {hasUserFillUpInputs && canSubmitInputs && (
                        <DebugContent
                          parameters={inputList}
                          message={message}
                          ok={handleOk(message)}
                          isNext={false}
                          btnText={t('common.submit')}
                        ></DebugContent>
                      )}
                      {hasUserFillUpInputs && !canSubmitInputs && (
                        <div>
                          <MarkdownContent
                            content={message?.data?.tips}
                            loading={false}
                          ></MarkdownContent>
                          <div>
                            {inputList.map((item) => (
                              <div key={item.key}>{item.value}</div>
                            ))}
                          </div>
                        </div>
                      )}
                    </MessageItem>
                  );
                }}
              />
            )}
          </div>
        )}
        <section className="p-5 pt-0">
          {/* The SSE stream and its message state are shared by every
              session of this canvas, so the input stays disabled while any
              session is streaming: a second concurrent stream would
              interleave its frames into the same answer list. */}
          <div className="mx-auto w-full max-w-[clamp(780px,60%,1120px)]">
            {!isEmbedSession && beginInputs.length > 0 && (
              <SessionParameterBar
                beginInputs={beginInputs}
                params={beginParams}
                missing={isBeginParamsMissing}
                onFill={openParameterDialog}
              />
            )}
            <NextMessageInput
              value={value}
              sendLoading={sendLoading}
              disabled={inputDisabled}
              sendDisabled={sendLoading || inputDisabled}
              isUploading={isUploading || isWaiting}
              onPressEnter={handleSessionPressEnter}
              onInputChange={handleInputChange}
              stopOutputMessage={stopOutputMessage}
              onUpload={handleUploadFile}
              removeFile={removeFile}
              conversationId=""
            />
          </div>
        </section>
      </section>

      {!isEmbedSession && parameterDialogVisible && beginInputs.length > 0 && (
        <ParameterDialog
          ok={handleParametersOk}
          hideModal={hideParameterDialog}
          closable
          data={beginInputs.reduce(
            (acc, item) => {
              const { key, ...rest } = item;
              acc[key] = rest;
              return acc;
            },
            {} as Record<string, Omit<BeginQuery, 'key'>>,
          )}
        />
      )}

      {visible && (
        <PdfSheet
          visible={visible}
          hideModal={hideModal}
          documentId={documentId}
          chunk={selectedChunk}
        />
      )}
    </>
  );
}
