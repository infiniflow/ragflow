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

import { zodResolver } from '@hookform/resolvers/zod';
import { useCallback, useMemo, useState } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';

import type { CreateDirectoryFormValues } from '../interface';

export function useCreateDirectory() {
  const [open, setOpen] = useState(false);
  const [loading, setLoading] = useState(false);

  const FormSchema = useMemo(
    () =>
      z.object({
        name: z.string().min(1).trim(),
        rule: z.string().optional(),
      }),
    [],
  );

  const form = useForm<CreateDirectoryFormValues>({
    resolver: zodResolver(FormSchema),
    defaultValues: { name: '', rule: '' },
  });

  const showModal = useCallback(() => {
    form.reset({ name: '', rule: '' });
    setOpen(true);
  }, [form]);

  const hideModal = useCallback(() => {
    setOpen(false);
    form.reset({ name: '', rule: '' });
  }, [form]);

  const handleOk = useCallback(
    async (values: CreateDirectoryFormValues) => {
      setLoading(true);
      try {
        // TODO: Replace with real API call
        console.log('Create directory:', values);
        setOpen(false);
        form.reset({ name: '', rule: '' });
      } finally {
        setLoading(false);
      }
    },
    [form],
  );

  return {
    open,
    loading,
    form,
    showModal,
    hideModal,
    handleOk,
  };
}
