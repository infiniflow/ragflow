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

import dayjs, { type ConfigType } from 'dayjs';
import relativeTime from 'dayjs/plugin/relativeTime';

dayjs.extend(relativeTime);

export function formatRelativeTime(timestamp?: number) {
  if (!timestamp) {
    return '';
  }
  const date = dayjs(timestamp);
  // Relative within 30 days like GitHub; show the concrete date beyond that.
  return date.isBefore(dayjs().subtract(30, 'day'))
    ? date.format('YYYY-MM-DD')
    : date.fromNow();
}

export function formatDate(date: ConfigType) {
  if (!date) {
    return '';
  }
  return dayjs(date).format('YYYY-MM-DD HH:mm:ss');
}

export function formatTime(date: ConfigType) {
  if (!date) {
    return '';
  }
  return dayjs(date).format('HH:mm:ss');
}

export function today() {
  return formatDate(dayjs());
}

export function lastDay() {
  return formatDate(dayjs().subtract(1, 'days'));
}

export function lastWeek() {
  return formatDate(dayjs().subtract(1, 'weeks'));
}

export function formatPureDate(date: ConfigType) {
  if (!date) {
    return '';
  }
  return dayjs(date).format('YYYY-MM-DD');
}

export function formatStandardDate(date: ConfigType) {
  if (!date) {
    return '';
  }
  const parsedDate = dayjs(date);
  if (!parsedDate.isValid()) {
    return '';
  }
  return parsedDate.format('YYYY-MM-DD');
}

export function formatIsoDateTime(timestamp_ms: number): string {
  if (!timestamp_ms) {
    return '';
  }
  return dayjs(timestamp_ms).format('YYYY-MM-DDTHH:mm:ssZ');
}

export function formatSecondsToHumanReadable(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) {
    return '0s';
  }

  const totalMs = Math.round(seconds * 1000);
  const h = Math.floor(totalMs / 3_600_000);
  const m = Math.floor((totalMs % 3_600_000) / 60_000);
  const remainingMs = totalMs % 60_000;
  const parts: string[] = [];
  if (h > 0) parts.push(`${h}h`);
  if (m > 0) parts.push(`${m}m`);
  if (remainingMs > 0 || parts.length === 0) {
    const formattedSeconds = (remainingMs / 1000)
      .toFixed(3)
      .replace(/\.?0+$/, '');
    parts.push(`${formattedSeconds}s`);
  }

  return parts.join(' ');
}
