#
#  Copyright 2025 The InfiniFlow Authors. All Rights Reserved.
#
#  Licensed under the Apache License, Version 2.0 (the "License");
#  you may not use this file except in compliance with the License.
#  You may obtain a copy of the License at
#
#      http://www.apache.org/licenses/LICENSE-2.0
#
#  Unless required by applicable law or agreed to in writing, software
#  distributed under the License is distributed on an "AS IS" BASIS,
#  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
#  See the License for the specific language governing permissions and
#  limitations under the License.
#


class Base:
    def __init__(self, rag, res_dict):
        self.rag = rag
        self.__shadowed_fields = {}
        self._update_from_dict(rag, res_dict)

    def _private_prefixes(self):
        return tuple(f"_{stripped}__" for cls in type(self).__mro__ if (stripped := cls.__name__.lstrip("_")))

    def _shadows_protected_attr(self, key):
        if not isinstance(key, str):
            return False
        if key == "rag":
            return True
        for cls in type(self).__mro__:
            if key in cls.__dict__:
                attr = cls.__dict__[key]
                return callable(attr) or isinstance(attr, (classmethod, staticmethod))
        return False

    def _update_from_dict(self, rag, res_dict):
        if not res_dict:
            return
        private_prefixes = self._private_prefixes()
        shadowed = self.__dict__.setdefault("_Base__shadowed_fields", {})
        for k, v in res_dict.items():
            if isinstance(k, str) and (k in ("__dict__", "__class__", "__weakref__") or k.startswith(private_prefixes)):
                continue
            wrapped = Base(rag, v) if isinstance(v, dict) else v
            if self._shadows_protected_attr(k):
                if k != "rag":
                    self.__dict__.pop(k, None)
                shadowed[k] = wrapped
            else:
                self.__dict__[k] = wrapped

    @staticmethod
    def _serialize_value(value):
        if isinstance(value, Base):
            return Base._serialize_value(value.to_json())
        if isinstance(value, dict):
            return {k: Base._serialize_value(v) for k, v in value.items()}
        if isinstance(value, list):
            return [Base._serialize_value(v) for v in value]
        if isinstance(value, tuple):
            return tuple(Base._serialize_value(v) for v in value)
        return value

    def to_json(self):
        # Name-mangled private attributes (e.g. Session.__session_type,
        # stored as _Session__session_type) are internal state, not
        # server fields, and must not leak into the serialized form.
        excluded_prefixes = ("__", *self._private_prefixes())
        pr = {}
        for name in dir(self):
            if name.startswith(excluded_prefixes) or name == "rag":
                continue
            value = getattr(self, name)
            if not callable(value):
                pr[name] = self._serialize_value(value)
        for name, value in self.__dict__.get("_Base__shadowed_fields", {}).items():
            if not name.startswith(excluded_prefixes) and not callable(value) and (name == "rag" or name not in pr):
                pr[name] = self._serialize_value(value)
        return pr

    def post(self, path, json=None, stream=False, files=None):
        res = self.rag.post(path, json, stream=stream, files=files)
        return res

    def get(self, path, params=None):
        res = self.rag.get(path, params)
        return res

    def rm(self, path, json):
        res = self.rag.delete(path, json)
        return res

    def put(self, path, json):
        res = self.rag.put(path, json)
        return res

    def patch(self, path, json):
        res = self.rag.patch(path, json)
        return res

    def __str__(self):
        return str(self.to_json())
