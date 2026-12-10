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

import classNames from 'classnames';
import { XlsPreview } from './xls-preview';
import { useFetchExcel } from './hooks';

interface ExcelCsvPreviewerProps {
  className?: string;
  url: string;
  /** [sheetIndex(1-based), rowStart, rowEnd, colStart, colEnd] */
  positions?: number[][];
}

const WorkbookPreview: React.FC<ExcelCsvPreviewerProps> = ({
  className,
  url,
  positions,
}) => {
  const { containerRef } = useFetchExcel(url, positions);

  return (
    <div
      ref={containerRef}
      className={classNames(
        'relative w-full h-full p-4 bg-background-paper border border-border-normal rounded-md excel-csv-previewer',
        className,
      )}
    ></div>
  );
};

export function ExcelCsvPreviewer({
  fileType,
  ...props
}: ExcelCsvPreviewerProps & { fileType: string }) {
  return fileType === 'xls' ? (
    <XlsPreview key={props.url} {...props} />
  ) : (
    <WorkbookPreview {...props} />
  );
}
