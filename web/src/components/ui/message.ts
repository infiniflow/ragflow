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

const configuration: ExternalToast = { duration: 2500, position: 'top-center' };

type MessageOptions = {
  message: string;
  description?: string;
  duration?: number;
};

const message = {
  success: (msg: string) => {
    toast.success(msg, configuration);
  },
  error: (msg: string | MessageOptions, data?: ExternalToast) => {
    let messageText: string;
    let options: ExternalToast = { ...configuration };

    if (typeof msg === 'object') {
      // Object-style call: message.error({ message: '...', description: '...', duration: 3 })
      messageText = msg.message;
      if (msg.description) {
        messageText += `\n${msg.description}`;
      }
      if (msg.duration !== undefined) {
        options.duration = msg.duration * 1000; // Convert to milliseconds
      }
    } else {
      // String-style call: message.error('text', { description: '...' })
      messageText = msg;
      if (data?.description) {
        messageText += `\n${data.description}`;
      }
      options = { ...options, ...data };
    }

    toast.error(messageText, options);
  },
  warning: (msg: string) => {
    toast.warning(msg, configuration);
  },
  info: (msg: string) => {
    toast.info(msg, configuration);
  },
};
export default message;
