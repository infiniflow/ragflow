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

import { useShowEmbedModal } from '@/components/embed-dialog/use-show-embed-dialog';
import { Button } from '@/components/ui/button';
import { SharedFrom } from '@/constants/chat';
import { Routes } from '@/routes';
import { LucideSend } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { useFetchSearchDetail } from '../next-searches/hooks';
import EmbedAppModal from './embed-app-modal';

export function SearchEmbedButton() {
  const { t } = useTranslation();
  const { data: searchData } = useFetchSearchDetail();
  const { showEmbedModal, hideEmbedModal, embedVisible, beta } =
    useShowEmbedModal();

  return (
    <>
      <Button
        variant="ghost"
        onClick={showEmbedModal}
        data-testid="search-detail-embed-open"
      >
        <LucideSend />
        {t('common.embedIntoSite')}
      </Button>
      <EmbedAppModal
        open={embedVisible}
        setOpen={hideEmbedModal}
        url={Routes.SearchShare}
        token={searchData?.id as string}
        from={SharedFrom.Search}
        beta={beta}
      />
    </>
  );
}
