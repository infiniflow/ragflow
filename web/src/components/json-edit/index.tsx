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

import React, { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import './css/cloud9_night.less';
import './css/index.less';
import { JsonEditorOptions, JsonEditorProps } from './interface';

const defaultConfig: JsonEditorOptions = {
  mode: 'code',
  modes: ['tree', 'code'],
  history: false,
  search: false,
  mainMenuBar: false,
  navigationBar: false,
  enableSort: false,
  enableTransform: false,
  indentation: 2,
};

const JsonEditor: React.FC<JsonEditorProps> = ({
  value,
  onChange,
  height = '400px',
  className = '',
  options = {},
  defaultExpanded = false,
}) => {
  const containerRef = useRef<HTMLDivElement>(null);
  const editorRef = useRef<any>(null);
  const { i18n } = useTranslation();
  const currentLanguageRef = useRef<string>(i18n.language);
  const [isLoading, setIsLoading] = useState(true);

  useEffect(() => {
    let isMounted = true;

    const initEditor = async () => {
      if (typeof window !== 'undefined') {
        try {
          const JSONEditorModule = await import('jsoneditor');
          const JSONEditor = JSONEditorModule.default || JSONEditorModule;

          await import('jsoneditor/dist/jsoneditor.min.css');

          if (isMounted && containerRef.current) {
            // Default configuration options
            const defaultOptions: JsonEditorOptions = {
              ...defaultConfig,
              language: i18n.language === 'zh' ? 'zh-CN' : 'en',
              onChange: () => {
                if (editorRef.current && onChange) {
                  try {
                    const updatedJson = editorRef.current.get();
                    onChange(updatedJson);
                  } catch (err) {
                    // Do not trigger onChange when parsing error occurs
                    console.error(err);
                  }
                }
              },
              ...options, // Merge user provided options with defaults
            };

            editorRef.current = new JSONEditor(
              containerRef.current,
              defaultOptions,
            );

            if (value) {
              editorRef.current.set(value);

              if (defaultExpanded) {
                editorRef.current.expandAll?.();
              }
            }

            setIsLoading(false);
          }
        } catch (error) {
          console.error('Failed to load jsoneditor:', error);
          if (isMounted) {
            setIsLoading(false);
          }
        }
      }
    };

    initEditor();

    return () => {
      isMounted = false;
      if (editorRef.current) {
        if (typeof editorRef.current.destroy === 'function') {
          editorRef.current.destroy();
        }
        editorRef.current = null;
      }
    };
  }, []);

  useEffect(() => {
    // Update language when i18n language changes
    // Since JSONEditor doesn't have a setOptions method, we need to recreate the editor
    if (editorRef.current && currentLanguageRef.current !== i18n.language) {
      currentLanguageRef.current = i18n.language;

      // Save current data
      let currentData;
      try {
        currentData = editorRef.current.get();
      } catch (e) {
        console.error(e);
        // If there's an error getting data, use the passed value or empty object
        currentData = value || {};
      }

      // Destroy the current editor
      if (typeof editorRef.current.destroy === 'function') {
        editorRef.current.destroy();
      }

      // Recreate the editor with new language
      const initEditorWithNewLanguage = async () => {
        try {
          const JSONEditorModule = await import('jsoneditor');
          const JSONEditor = JSONEditorModule.default || JSONEditorModule;

          const newOptions: JsonEditorOptions = {
            ...defaultConfig,
            language: i18n.language === 'zh' ? 'zh-CN' : 'en',
            onChange: () => {
              if (editorRef.current && onChange) {
                try {
                  const updatedJson = editorRef.current.get();
                  onChange(updatedJson);
                } catch (err) {
                  console.error(err);
                  // Do not trigger onChange when parsing error occurs
                }
              }
            },
            ...options, // Merge user provided options with defaults
          };

          editorRef.current = new JSONEditor(containerRef.current, newOptions);
          editorRef.current.set(currentData);

          if (defaultExpanded) {
            editorRef.current.expandAll?.();
          }
        } catch (error) {
          console.error(
            'Failed to reload jsoneditor with new language:',
            error,
          );
        }
      };

      initEditorWithNewLanguage();
    }
  }, [i18n.language, value, onChange, options, defaultExpanded]);

  useEffect(() => {
    if (editorRef.current && value !== undefined) {
      try {
        // Only update the editor when the value actually changes
        const currentJson = editorRef.current.get();
        if (JSON.stringify(currentJson) !== JSON.stringify(value)) {
          editorRef.current.set(value);

          if (defaultExpanded) {
            editorRef.current.expandAll?.();
          }
        }
      } catch (err) {
        console.error(err);
        // Skip update if there is a syntax error in the current editor
        editorRef.current.set(value);

        if (defaultExpanded) {
          editorRef.current.expandAll?.();
        }
      }
    }
  }, [value, defaultExpanded]);

  return (
    <div
      ref={containerRef}
      style={{ height }}
      className={`ace-tomorrow-night w-full border border-border-button rounded-lg overflow-hidden bg-bg-input ${className} `}
    >
      {isLoading && (
        <div className="flex items-center justify-center h-full">
          <div className="text-text-secondary">Loading editor...</div>
        </div>
      )}
    </div>
  );
};

export default JsonEditor;
