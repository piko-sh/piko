-- Copyright 2026 PolitePixels Limited
--
-- Licensed under the Apache License, Version 2.0 (the "License");
-- you may not use this file except in compliance with the License.
-- You may obtain a copy of the License at
--
--     http://www.apache.org/licenses/LICENSE-2.0
--
-- Unless required by applicable law or agreed to in writing, software
-- distributed under the License is distributed on an "AS IS" BASIS,
-- WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
-- See the License for the specific language governing permissions and
-- limitations under the License.

-- This project stands against fascism, authoritarianism, and all forms of
-- oppression. We built this to empower people, not to enable those who would
-- strip others of their rights and dignity.

-- Rows hold binary frames that earlier releases cannot read, so they are removed before
-- the columns return to JSON text.
DELETE FROM orchestrator_tasks;

ALTER TABLE orchestrator_tasks DROP COLUMN IF EXISTS payload;
ALTER TABLE orchestrator_tasks DROP COLUMN IF EXISTS config;
ALTER TABLE orchestrator_tasks DROP COLUMN IF EXISTS result;
ALTER TABLE orchestrator_tasks DROP COLUMN IF EXISTS rerun_payload;
ALTER TABLE orchestrator_tasks DROP COLUMN IF EXISTS rerun_config;

ALTER TABLE orchestrator_tasks ADD COLUMN IF NOT EXISTS payload TEXT NOT NULL DEFAULT '{}';
ALTER TABLE orchestrator_tasks ADD COLUMN IF NOT EXISTS config TEXT NOT NULL DEFAULT '{}';
ALTER TABLE orchestrator_tasks ADD COLUMN IF NOT EXISTS result TEXT;
ALTER TABLE orchestrator_tasks ADD COLUMN IF NOT EXISTS rerun_payload TEXT;
ALTER TABLE orchestrator_tasks ADD COLUMN IF NOT EXISTS rerun_config TEXT;
