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

import { hexStringToUint8Array } from '@/utils/common-util';
import { SpeechPlayer } from 'openai-speech-stream-player';
import { useCallback, useEffect, useRef, useState } from 'react';
import { useSpeechWithSse } from './logic-hooks';

export const useSpeech = (content: string, audioBinary?: string) => {
  const ref = useRef<HTMLAudioElement>(null);
  const { read } = useSpeechWithSse();
  const player = useRef<Promise<SpeechPlayer>>();
  const wav = useRef<HTMLAudioElement>();
  const pending = useRef<{ controller: AbortController; streaming: boolean }>();
  const [isPlaying, setIsPlaying] = useState(false);

  const getPlayer = useCallback(() => {
    if (!player.current) {
      const stream = new SpeechPlayer({
        audio: ref.current!,
        onPlaying: () => setIsPlaying(true),
        onPause: () => setIsPlaying(false),
        mimeType:
          typeof MediaSource !== 'undefined' &&
          MediaSource.isTypeSupported('audio/mpeg')
            ? 'audio/mpeg'
            : 'audio/mp4; codecs="mp4a.40.2"',
      });
      player.current = stream.init().then(() => stream);
    }
    return player.current;
  }, []);

  const stopRead = useCallback(() => {
    const audio = wav.current;
    if (!pending.current && !audio) return;
    pending.current?.controller.abort();
    pending.current = undefined;
    if (audio) {
      wav.current = undefined;
      audio.onended = audio.onerror = null;
      audio.pause();
      URL.revokeObjectURL(audio.src);
    }
    setIsPlaying(false);
  }, []);

  useEffect(() => stopRead, [stopRead]);

  useEffect(() => {
    // Text can grow while the player is still buffering a read-aloud response.
    // Keep the stream and its pause control together until the user stops it.
    if (!pending.current?.streaming) stopRead();
  }, [content, stopRead]);

  const handleRead = useCallback(async () => {
    if (isPlaying) {
      setIsPlaying(false);
      pending.current?.controller.abort();
      if (wav.current) {
        wav.current.pause();
      } else {
        const stream = await player.current;
        await stream?.pause();
      }
      return;
    }

    setIsPlaying(true);
    const request = { controller: new AbortController(), streaming: false };
    pending.current = request;
    const { signal } = request.controller;
    try {
      if (wav.current) {
        await wav.current.play();
        return;
      }
      const response = await read({ text: content }, signal);
      if (signal.aborted) return;
      const type = response.headers
        .get('Content-Type')
        ?.split(';')[0]
        .trim()
        .toLowerCase();
      if (!response.ok || type === 'application/json') {
        stopRead();
        return;
      }
      if (type !== 'audio/wav') {
        const stream = await getPlayer();
        if (signal.aborted) return;
        request.streaming = true;
        await stream.feedWithResponse(response);
        return;
      }

      // The server assembles a complete WAV. Keep the stream player's
      // MediaSource attached to its own element for subsequent MP3 reads.
      const blob = await response.blob();
      if (signal.aborted) return;
      const audio = new Audio();
      wav.current = audio;
      audio.src = URL.createObjectURL(blob);
      audio.onended = audio.onerror = stopRead;
      await audio.play();
    } catch (error) {
      if (!signal.aborted) {
        if (
          wav.current &&
          error instanceof DOMException &&
          error.name === 'NotAllowedError'
        ) {
          // Retry play() directly on the next click, without another TTS request.
          setIsPlaying(false);
          return;
        }
        stopRead();
        console.warn(error);
      }
    } finally {
      if (pending.current === request) pending.current = undefined;
    }
  }, [content, isPlaying, read, getPlayer, stopRead]);

  useEffect(() => {
    if (!audioBinary) return;
    const units = hexStringToUint8Array(audioBinary);
    if (units) {
      getPlayer()
        .then((stream) => stream.feed(units))
        .catch(console.warn);
    }
  }, [audioBinary, getPlayer]);

  return { ref, handleRead, isPlaying };
};
