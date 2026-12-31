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

import { Images } from '@/constants/common';
import { restAPIv1 } from '@/utils/api';
import { useParams, useSearchParams } from 'react-router';
// import Docx from './docx';
// import Excel from './excel';
// import Image from './image';
// import Md from './md';
// import Pdf from './pdf';
// import Text from './text';

import { DocPreviewer } from '@/components/document-preview/doc-preview';
import { EmlPreviewer } from '@/components/document-preview/eml-preview';
import { EpubPreviewer } from '@/components/document-preview/epub-preview';
import { ExcelCsvPreviewer } from '@/components/document-preview/excel-preview';
import { HtmlPreviewer } from '@/components/document-preview/html-preview';
import { ImagePreviewer } from '@/components/document-preview/image-preview';
import Md from '@/components/document-preview/md';
import PdfPreview from '@/components/document-preview/pdf-preview';
import { PptPreviewer } from '@/components/document-preview/ppt-preview';
import { TxtPreviewer } from '@/components/document-preview/txt-preview';
import { CadPreview } from '@/ee/components/document-preview/cad-preview';
import { DiagramPreview } from '@/ee/components/document-preview/diagram-preview';
import CSVFileViewer from '@/components/document-preview/csv-preview';
// import styles from './index.less';

// TODO: The interface returns an incorrect content-type for the SVG.

function isDelimitedExtension(ext: string | undefined): ext is 'csv' | 'tsv' {
  return ext === 'csv' || ext === 'tsv';
}

const DocumentViewer = () => {
  const { id: documentId } = useParams();
  const [currentQueryParameters] = useSearchParams();
  const ext = currentQueryParameters.get('ext')?.toLowerCase();
  const resource =
    currentQueryParameters.get('resource') === 'files' ? 'files' : 'document';
  const api =
    resource === 'files'
      ? `${restAPIv1}/files/${documentId}`
      : `${restAPIv1}/documents/${documentId}/preview`;
  // request.head

  return (
    <section className="w-full h-full">
      {Images.includes(ext!) && (
        <div className="flex w-full h-full items-center justify-center">
          {/* <Image src={api} preview={false}></Image> */}
          <ImagePreviewer className="w-full !h-dvh p-5" url={api} />
        </div>
      )}
      {(ext === 'html' || ext === 'htm') && (
        <HtmlPreviewer className="!h-dvh" url={api} />
      )}

      {ext === 'eml' && <EmlPreviewer className="!h-dvh" url={api} />}

      {(ext === 'md' || ext === 'mdx') && (
        <Md url={api} className="!h-dvh p-5"></Md>
      )}
      {ext === 'txt' && <TxtPreviewer url={api}></TxtPreviewer>}

      {ext === 'epub' && (
        <EpubPreviewer url={api} className="!h-dvh p-5"></EpubPreviewer>
      )}

      {ext === 'pdf' && (
        <PdfPreview url={api} className="!h-dvh p-5"></PdfPreview>
      )}
      <CadPreview className="!h-dvh p-5" fileType={ext ?? ''} url={api} />
      <DiagramPreview className="!h-dvh p-5" fileType={ext ?? ''} url={api} />
      {(ext === 'xlsx' || ext === 'xls') && (
        <ExcelCsvPreviewer url={api}></ExcelCsvPreviewer>
      )}
      {isDelimitedExtension(ext) && (
        <section className="m-1">
          <CSVFileViewer url={api} fileType={ext} />
        </section>
      )}

      {ext === 'docx' && <DocPreviewer url={api}></DocPreviewer>}

      {(ext === 'ppt' || ext === 'pptx') && (
        <PptPreviewer url={api} className="!h-dvh p-5"></PptPreviewer>
      )}
    </section>
  );
};

export default DocumentViewer;
