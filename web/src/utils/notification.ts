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

import { ExternalToast, toast } from 'sonner';
import { ReactNode } from 'react';

const defaultConfig: ExternalToast = { duration: 4000, position: 'top-right' };

type NotificationOptions = {
  message: string;
  // A string keeps the established two-line notice; a node (a list of reasons,
  // say) is handed to sonner as the description so it keeps its shape.
  description?: ReactNode;
  duration?: number;
};

// noticeBody splits an options object into the toast's text and its description.
// An empty string is "no description", the reading the callers that pass an
// optional one rely on: handing sonner '' would draw an empty second line.
const noticeBody = (options: NotificationOptions) => {
  if (typeof options.description === 'string') {
    return options.description
      ? {
          message: `${options.message}\n${options.description}`,
          description: undefined,
        }
      : { message: options.message, description: undefined };
  }
  return { message: options.message, description: options.description };
};

const notification = {
  success: (options: NotificationOptions) => {
    const { message, description } = noticeBody(options);
    toast.success(message, {
      ...defaultConfig,
      description,
      duration: options.duration
        ? options.duration * 1000
        : defaultConfig.duration,
    });
  },
  error: (options: NotificationOptions) => {
    const { message, description } = noticeBody(options);
    toast.error(message, {
      ...defaultConfig,
      description,
      duration: options.duration
        ? options.duration * 1000
        : defaultConfig.duration,
    });
  },
  warning: (options: NotificationOptions) => {
    const { message, description } = noticeBody(options);
    toast.warning(message, {
      ...defaultConfig,
      description,
      duration: options.duration
        ? options.duration * 1000
        : defaultConfig.duration,
    });
  },
  info: (options: NotificationOptions) => {
    const { message, description } = noticeBody(options);
    toast.info(message, {
      ...defaultConfig,
      description,
      duration: options.duration
        ? options.duration * 1000
        : defaultConfig.duration,
    });
  },
};

export default notification;
