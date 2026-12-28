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

import { memo } from 'react';
import { SearchApiTimePeriod, initialSearchApiValues } from '../../constant';
import { INextOperatorForm } from '../../interface';
import {
  GoogleSearchProviderFormConfig,
  GoogleSearchProviderNodeForm,
} from '../components/google-search-provider-form';

export const SearchApiFormConfig: GoogleSearchProviderFormConfig = {
  apiKeyTipKey: 'searchApiApiKeyTip',
  timePeriodLabelKey: 'searchApiTimePeriod',
  timePeriodTipKey: 'searchApiTimePeriodTip',
  timePeriodOptionKeys: {
    [SearchApiTimePeriod.Any]: 'searchApiTimePeriodAny',
    [SearchApiTimePeriod.LastHour]: 'searchApiTimePeriodHour',
    [SearchApiTimePeriod.LastDay]: 'searchApiTimePeriodDay',
    [SearchApiTimePeriod.LastWeek]: 'searchApiTimePeriodWeek',
    [SearchApiTimePeriod.LastMonth]: 'searchApiTimePeriodMonth',
    [SearchApiTimePeriod.LastYear]: 'searchApiTimePeriodYear',
  },
  initialValues: initialSearchApiValues,
};

function SearchApiForm(props: INextOperatorForm) {
  return (
    <GoogleSearchProviderNodeForm {...props} config={SearchApiFormConfig} />
  );
}

export default memo(SearchApiForm);
