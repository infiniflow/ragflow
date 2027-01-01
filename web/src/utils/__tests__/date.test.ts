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

import dayjs from 'dayjs';
import relativeTime from 'dayjs/plugin/relativeTime';

dayjs.extend(relativeTime);

const NativeDate = globalThis.Date;
const ClientOffsetMilliseconds = 6 * 60 * 60 * 1000;

class ClientTimezoneDate extends NativeDate {
  private inClientZone() {
    return new NativeDate(this.getTime() + ClientOffsetMilliseconds);
  }

  getTimezoneOffset() {
    return -360;
  }

  getFullYear() {
    return this.inClientZone().getUTCFullYear();
  }

  getMonth() {
    return this.inClientZone().getUTCMonth();
  }

  getDate() {
    return this.inClientZone().getUTCDate();
  }

  getDay() {
    return this.inClientZone().getUTCDay();
  }

  getHours() {
    return this.inClientZone().getUTCHours();
  }

  getMinutes() {
    return this.inClientZone().getUTCMinutes();
  }

  getSeconds() {
    return this.inClientZone().getUTCSeconds();
  }

  getMilliseconds() {
    return this.inClientZone().getUTCMilliseconds();
  }
}

globalThis.Date = ClientTimezoneDate as unknown as DateConstructor;

const {
  formatDate,
  formatPureDate,
  formatRelativeTime,
  formatSecondsToHumanReadable,
  formatStandardDate,
  formatTime,
} = jest.requireActual('../date') as typeof import('../date');

afterAll(() => {
  globalThis.Date = NativeDate;
});

describe('date display formatting', () => {
  const timestamp = Date.UTC(2026, 10, 13, 7, 25, 7);

  test.each([
    ['an offset-bearing string', '2026-11-13T15:25:07+08:00'],
    ['a UTC string', '2026-11-13T07:25:07Z'],
    ['an epoch-millisecond timestamp', timestamp],
  ])('formats %s in the client timezone', (_, value) => {
    expect(formatDate(value)).toBe('2026-11-13 13:25:07');
  });

  test('uses the client date when timezone conversion crosses midnight', () => {
    expect(formatDate('2026-11-13T23:30:00-05:00')).toBe('2026-11-14 10:30:00');
  });

  test('formats date-only and time-only displays with their own precision', () => {
    expect(formatPureDate(timestamp)).toBe('2026-11-13');
    expect(formatStandardDate(timestamp)).toBe('2026-11-13');
    expect(formatTime(timestamp)).toBe('13:25:07');
  });
});

describe('formatSecondsToHumanReadable', () => {
  test('formats sub-minute durations in seconds', () => {
    expect(formatSecondsToHumanReadable(0)).toBe('0s');
    expect(formatSecondsToHumanReadable(30)).toBe('30s');
  });

  test('strips trailing zeros from fractional seconds', () => {
    expect(formatSecondsToHumanReadable(1.5)).toBe('1.5s');
  });

  test('does not emit a trailing space for whole minutes or hours', () => {
    expect(formatSecondsToHumanReadable(60)).toBe('1m');
    expect(formatSecondsToHumanReadable(3600)).toBe('1h');
    expect(formatSecondsToHumanReadable(7200)).toBe('2h');
  });

  test('does not emit a trailing space when seconds are zero', () => {
    expect(formatSecondsToHumanReadable(3660)).toBe('1h 1m');
    expect(formatSecondsToHumanReadable(5400)).toBe('1h 30m');
  });

  test('joins non-zero hour/minute/second parts with a single space', () => {
    expect(formatSecondsToHumanReadable(90)).toBe('1m 30s');
    expect(formatSecondsToHumanReadable(125)).toBe('2m 5s');
    expect(formatSecondsToHumanReadable(3661)).toBe('1h 1m 1s');
  });

  test('carries rounding across minute and hour boundaries', () => {
    expect(formatSecondsToHumanReadable(59.9999)).toBe('1m');
    expect(formatSecondsToHumanReadable(3599.9999)).toBe('1h');
  });

  test('omits zero seconds when sub-millisecond remainder rounds to zero', () => {
    expect(formatSecondsToHumanReadable(60.0001)).toBe('1m');
    expect(formatSecondsToHumanReadable(0.0001)).toBe('0s');
  });

  test('returns "0s" for negative or non-finite input', () => {
    expect(formatSecondsToHumanReadable(-5)).toBe('0s');
    expect(formatSecondsToHumanReadable(NaN)).toBe('0s');
    expect(formatSecondsToHumanReadable(Infinity)).toBe('0s');
    expect(formatSecondsToHumanReadable(-Infinity)).toBe('0s');
  });
});

describe('formatRelativeTime', () => {
  it('returns an empty string for missing timestamps', () => {
    expect(formatRelativeTime(undefined)).toBe('');
  });

  it('formats timestamps within 30 days as relative time', () => {
    expect(formatRelativeTime(dayjs().subtract(22, 'minute').valueOf())).toBe(
      '22 minutes ago',
    );
    expect(formatRelativeTime(dayjs().subtract(5, 'hour').valueOf())).toBe(
      '5 hours ago',
    );
    expect(formatRelativeTime(dayjs().subtract(29, 'day').valueOf())).toBe(
      'a month ago',
    );
  });

  it('formats timestamps beyond 30 days as a concrete date', () => {
    const oldDate = dayjs().subtract(31, 'day');
    expect(formatRelativeTime(oldDate.valueOf())).toBe(
      oldDate.format('YYYY-MM-DD'),
    );
  });
});
