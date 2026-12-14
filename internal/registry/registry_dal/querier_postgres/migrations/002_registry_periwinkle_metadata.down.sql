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

-- Reverses the hard cut back to the FlatBuffers payload column. Periwinkle payloads
-- cannot be converted back, so every artefact layer and release lease is discarded again
-- and blob reference counts are reset to zero, as in the up migration. The blob GC hold
-- table is removed with the Periwinkle layout it protected.
DELETE FROM registry_variant_chunk;
DELETE FROM registry_variant_tag;
DELETE FROM registry_variant;
DELETE FROM registry_desired_profile;
DELETE FROM registry_artefact;
DELETE FROM registry_release_lease;
UPDATE registry_blob_reference SET ref_count = 0;

ALTER TABLE registry_artefact DROP COLUMN data_pwk;
ALTER TABLE registry_artefact ADD COLUMN data_fbs BYTEA NOT NULL;

ALTER TABLE registry_desired_profile DROP COLUMN profile_pwk;
ALTER TABLE registry_desired_profile ADD COLUMN params_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE registry_desired_profile ADD COLUMN tags_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE registry_desired_profile ADD COLUMN depends_on_json TEXT NOT NULL DEFAULT '[]';

DROP TABLE IF EXISTS registry_gc_hold;
