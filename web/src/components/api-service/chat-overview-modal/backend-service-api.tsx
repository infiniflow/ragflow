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

import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';

import { CopyToClipboardWithText } from '@/components/copy-to-clipboard';
import { useTranslate } from '@/hooks/common-hooks';

export interface ApiServiceInfo {
  title: string;
  serverLabel: string;
  serverUrl: string;
}

const BackendServiceApi = ({
  show,
  service,
}: {
  show(): void;
  service?: ApiServiceInfo;
}) => {
  const { t } = useTranslate('chat');

  return (
    <Card>
      <CardHeader>
        <div className="flex items-center gap-4">
          <CardTitle>{service?.title ?? 'RAGFlow API'}</CardTitle>
          <Button onClick={show}>{t('apiKey')}</Button>
        </div>
      </CardHeader>
      <CardContent>
        <div className="flex items-center gap-2">
          <b className="font-semibold">
            {service?.serverLabel ?? t('backendServiceApi')}
          </b>
          <CopyToClipboardWithText
            text={service?.serverUrl ?? location.origin}
          ></CopyToClipboardWithText>
        </div>
      </CardContent>
    </Card>
  );
};

export default BackendServiceApi;
