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

-- Task payloads, configs and results move from JSON text to binary Periwinkle frames.
-- Rows written by earlier releases hold JSON that the new readers cannot decode, so they
-- are removed before the columns change type.
DELETE FROM tasks;

ALTER TABLE tasks DROP COLUMN payload;
ALTER TABLE tasks DROP COLUMN config;
ALTER TABLE tasks DROP COLUMN result;
ALTER TABLE tasks DROP COLUMN rerun_payload;
ALTER TABLE tasks DROP COLUMN rerun_config;

ALTER TABLE tasks ADD COLUMN payload BLOB NOT NULL DEFAULT x'';
ALTER TABLE tasks ADD COLUMN config BLOB NOT NULL DEFAULT x'';
ALTER TABLE tasks ADD COLUMN result BLOB;
ALTER TABLE tasks ADD COLUMN rerun_payload BLOB;
ALTER TABLE tasks ADD COLUMN rerun_config BLOB;
