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

/**
 * Enterprise seam for the plan names. The enterprise build replaces this file
 * with the pricing catalogue; open source only needs the plan identifiers that
 * shared billing-gated code compares against.
 */

export enum PriceName {
  Trial = 'Trial',
  Starter = 'Starter',
  Pro = 'Pro',
  Enterprise = 'Enterprise',
}

export const PriceNameMapValue = {
  [PriceName.Trial]: 0,
  [PriceName.Starter]: 1,
  [PriceName.Pro]: 2,
  [PriceName.Enterprise]: 3,
};
