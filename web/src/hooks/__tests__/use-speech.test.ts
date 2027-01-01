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

import { act, renderHook } from '@testing-library/react';
import { SpeechPlayer } from 'openai-speech-stream-player';
import { useSpeech } from '../use-speech';

const mockRead = jest.fn();
jest.mock('@/hooks/logic-hooks', () => ({
  useSpeechWithSse: () => ({ read: mockRead }),
}));
jest.mock('openai-speech-stream-player');

function response(type: string) {
  return {
    ok: true,
    headers: new Headers({ 'Content-Type': type }),
    blob: jest.fn().mockResolvedValue(new Blob(['audio'], { type })),
  };
}

describe('useSpeech', () => {
  beforeEach(() => {
    jest.mocked(SpeechPlayer.prototype.init).mockResolvedValue(undefined);
    Object.assign(globalThis, {
      MediaSource: { isTypeSupported: () => true },
    });
    URL.createObjectURL = jest.fn().mockReturnValue('blob:speech');
    URL.revokeObjectURL = jest.fn();
    jest.spyOn(HTMLMediaElement.prototype, 'play').mockResolvedValue();
    jest
      .spyOn(HTMLMediaElement.prototype, 'pause')
      .mockImplementation(() => {});
  });

  afterEach(() => {
    jest.restoreAllMocks();
    jest.clearAllMocks();
  });

  it('plays WAV natively, releases it on end and still streams MP3', async () => {
    const wav = response('audio/wav; rate=24000');
    const mp3 = response('audio/mpeg');
    mockRead.mockResolvedValueOnce(wav).mockResolvedValueOnce(mp3);
    const { result } = renderHook(() => useSpeech('Hello'));

    await act(() => result.current.handleRead());

    expect(SpeechPlayer.prototype.feedWithResponse).not.toHaveBeenCalled();
    expect(HTMLMediaElement.prototype.play).toHaveBeenCalledTimes(1);
    const audio = jest.mocked(HTMLMediaElement.prototype.play).mock.contexts[0];
    expect(audio.src).toBe('blob:speech');
    expect(result.current.isPlaying).toBe(true);
    act(() => {
      audio.dispatchEvent(new Event('ended'));
    });
    expect(result.current.isPlaying).toBe(false);
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:speech');

    await act(() => result.current.handleRead());
    expect(SpeechPlayer.prototype.feedWithResponse).toHaveBeenCalledWith(mp3);
    expect(mp3.blob).not.toHaveBeenCalled();
  });

  it('pauses and resumes WAV without fetching again, then cleans up on unmount', async () => {
    mockRead.mockResolvedValueOnce(response('audio/wav'));
    const { result, unmount } = renderHook(() => useSpeech('Hello'));
    await act(() => result.current.handleRead());
    await act(() => result.current.handleRead());
    expect(HTMLMediaElement.prototype.pause).toHaveBeenCalled();
    expect(result.current.isPlaying).toBe(false);

    await act(() => result.current.handleRead());
    expect(mockRead).toHaveBeenCalledTimes(1);
    expect(HTMLMediaElement.prototype.play).toHaveBeenCalledTimes(2);
    unmount();
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:speech');
  });

  it('keeps playing streamed audio when the message text updates', async () => {
    const { result, rerender } = renderHook((text) => useSpeech(text, 'ff01'), {
      initialProps: 'First',
    });
    await act(async () => {
      jest.mocked(SpeechPlayer).mock.calls[0][0]?.onPlaying?.();
    });
    rerender('First sentence');
    expect(result.current.isPlaying).toBe(true);
    expect(SpeechPlayer.prototype.feed).toHaveBeenCalledWith(
      new Uint8Array([255, 1]),
    );
  });

  it('keeps an in-flight MP3 read pausable when the message text updates', async () => {
    mockRead.mockResolvedValueOnce(response('audio/mpeg'));
    let finish!: () => void;
    jest.mocked(SpeechPlayer.prototype.feedWithResponse).mockReturnValueOnce(
      new Promise<void>((resolve) => {
        finish = resolve;
      }),
    );
    const { result, rerender } = renderHook((text) => useSpeech(text), {
      initialProps: 'First',
    });
    await act(async () => {
      void result.current.handleRead();
    });
    expect(SpeechPlayer.prototype.feedWithResponse).toHaveBeenCalledTimes(1);
    const signal = mockRead.mock.calls[0][1];

    rerender('First sentence');
    expect(result.current.isPlaying).toBe(true);
    expect(signal.aborted).toBe(false);

    await act(() => result.current.handleRead());
    finish();
    expect(signal.aborted).toBe(true);
    expect(SpeechPlayer.prototype.pause).toHaveBeenCalledTimes(1);
    expect(result.current.isPlaying).toBe(false);
    expect(mockRead).toHaveBeenCalledTimes(1);
  });

  it('retries a blocked WAV on the next click without synthesizing again', async () => {
    mockRead.mockResolvedValueOnce(response('audio/wav'));
    const play = jest.mocked(HTMLMediaElement.prototype.play);
    play.mockRejectedValueOnce(new DOMException('Blocked', 'NotAllowedError'));
    const { result, rerender } = renderHook((text) => useSpeech(text), {
      initialProps: 'Hello',
    });

    await act(() => result.current.handleRead());
    expect(result.current.isPlaying).toBe(false);
    expect(URL.revokeObjectURL).not.toHaveBeenCalled();

    await act(() => result.current.handleRead());
    expect(result.current.isPlaying).toBe(true);
    expect(mockRead).toHaveBeenCalledTimes(1);
    expect(play).toHaveBeenCalledTimes(2);
    expect(play.mock.contexts[1]).toBe(play.mock.contexts[0]);

    rerender('Updated');
    expect(result.current.isPlaying).toBe(false);
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:speech');
  });

  it('cleans up after the browser rejects WAV playback', async () => {
    mockRead.mockResolvedValueOnce(response('audio/wav'));
    jest
      .mocked(HTMLMediaElement.prototype.play)
      .mockRejectedValueOnce(new Error('blocked'));
    jest.spyOn(console, 'warn').mockImplementation(() => {});
    const { result } = renderHook(() => useSpeech('Hello'));
    await act(() => result.current.handleRead());
    expect(result.current.isPlaying).toBe(false);
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:speech');
  });

  it('does not send a synthesis error to either player', async () => {
    mockRead.mockResolvedValueOnce(response('application/json; charset=utf-8'));
    const { result } = renderHook(() => useSpeech('Hello'));
    await act(() => result.current.handleRead());
    expect(result.current.isPlaying).toBe(false);
    expect(SpeechPlayer).not.toHaveBeenCalled();
    expect(URL.createObjectURL).not.toHaveBeenCalled();
  });

  it('ignores a WAV response arriving after the user stopped playback', async () => {
    let resolve!: (value: unknown) => void;
    mockRead.mockReturnValueOnce(
      new Promise((done) => {
        resolve = done;
      }),
    );
    const { result } = renderHook(() => useSpeech('Hello'));
    act(() => {
      void result.current.handleRead();
    });
    await act(() => result.current.handleRead());
    expect(mockRead.mock.calls[0][1].aborted).toBe(true);
    await act(async () => {
      resolve(response('audio/wav'));
    });
    expect(result.current.isPlaying).toBe(false);
    expect(URL.createObjectURL).not.toHaveBeenCalled();
    expect(SpeechPlayer.prototype.feedWithResponse).not.toHaveBeenCalled();
  });
});
