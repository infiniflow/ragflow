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

import { lazy, Suspense } from 'react';
import type {
  JSONSchema,
  ObjectJSONSchema,
  SchemaType,
} from '../../types/json-schema';
import { withObjectSchema } from '../../types/json-schema';
import type { ValidationTreeNode } from '../../types/validation';

// Lazy load specific type editors to avoid circular dependencies
const StringEditor = lazy(() => import('./types/string-editor'));
const NumberEditor = lazy(() => import('./types/number-editor'));
const BooleanEditor = lazy(() => import('./types/boolean-editor'));
const ObjectEditor = lazy(() => import('./types/object-editor'));
const ArrayEditor = lazy(() => import('./types/array-editor'));

export interface TypeEditorProps {
  schema: JSONSchema;
  validationNode: ValidationTreeNode | undefined;
  onChange: (schema: ObjectJSONSchema) => void;
  depth?: number;
}

const TypeEditor: React.FC<TypeEditorProps> = ({
  schema,
  validationNode,
  onChange,
  depth = 0,
}) => {
  const type = withObjectSchema(
    schema,
    (s) => (s.type || 'object') as SchemaType,
    'string' as SchemaType,
  );

  return (
    <Suspense fallback={<div>Loading editor...</div>}>
      {type === 'string' && (
        <StringEditor
          schema={schema}
          onChange={onChange}
          depth={depth}
          validationNode={validationNode}
        />
      )}
      {type === 'number' && (
        <NumberEditor
          schema={schema}
          onChange={onChange}
          depth={depth}
          validationNode={validationNode}
        />
      )}
      {type === 'integer' && (
        <NumberEditor
          schema={schema}
          onChange={onChange}
          depth={depth}
          validationNode={validationNode}
          integer
        />
      )}
      {type === 'boolean' && (
        <BooleanEditor
          schema={schema}
          onChange={onChange}
          depth={depth}
          validationNode={validationNode}
        />
      )}
      {type === 'object' && (
        <ObjectEditor
          schema={schema}
          onChange={onChange}
          depth={depth}
          validationNode={validationNode}
        />
      )}
      {type === 'array' && (
        <ArrayEditor
          schema={schema}
          onChange={onChange}
          depth={depth}
          validationNode={validationNode}
        />
      )}
    </Suspense>
  );
};

export default TypeEditor;
