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

export type PaginationProps = {
  current?: number;
  pageSize?: number;
  total?: number;
  showSizeChanger?: boolean;
  showQuickJumper?: boolean;
  pageSizeOptions?: number[];
  onChange?: (page: number, pageSize?: number) => void;
};

export type DefaultOptionType = {
  label: string | React.ReactNode;
  value: string | number;
  disabled?: boolean;
  children?: DefaultOptionType[];
};

export type UploadFile = {
  uid: string;
  name: string;
  status?: 'uploading' | 'done' | 'error' | 'removed';
  url?: string;
  thumbUrl?: string;
  response?: any;
  error?: any;
  size?: number;
  type?: string;
  lastModified?: number;
  percent?: number;
  originFileObj?: File;
};

export type TableRowSelection<T = any> = {
  selectedRowKeys?: React.Key[];
  onChange?: (selectedRowKeys: React.Key[], selectedRows: T[]) => void;
  getCheckboxProps?: (record: T) => {
    disabled?: boolean;
  };
};

export type FormInstance = {
  getFieldValue: (name: string | string[]) => any;
  getFieldsValue: (names?: string[]) => Record<string, any>;
  setFieldValue: (name: string | string[], value: any) => void;
  setFieldsValue: (values: Record<string, any>) => void;
  resetFields: (fields?: string[]) => void;
  validateFields: (fields?: string[]) => Promise<any>;
  getFieldsError: (fields?: string[]) => Array<{
    name: string | string[];
    errors: string[];
  }>;
  getFieldError: (name: string | string[]) => string[];
  isFieldTouched: (name: string | string[]) => boolean;
  isFieldsTouched: (fields?: string[]) => boolean;
};

export type FormListFieldData = {
  name: number;
  key: number;
  isListField?: boolean;
  fieldKey?: number;
};
