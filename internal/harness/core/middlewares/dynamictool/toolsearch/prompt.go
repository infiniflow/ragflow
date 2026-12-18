//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package toolsearch

// SearchToolPrompt is the system prompt for the tool search meta-tool.
const SearchToolPrompt = `You have access to a large collection of tools. 
To find the right tool, use the search_tools function with relevant keywords.
Select up to 3 most relevant tools and proceed with your task.`
