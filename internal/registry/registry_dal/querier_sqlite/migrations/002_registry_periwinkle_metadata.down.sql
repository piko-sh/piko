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
DELETE FROM variant_chunk;
DELETE FROM variant_tag;
DELETE FROM variant;
DELETE FROM desired_profile;
DELETE FROM artefact;
DELETE FROM release_lease;
UPDATE blob_reference SET ref_count = 0;

DROP TABLE artefact;
CREATE TABLE artefact (
  id TEXT NOT NULL,
  release_id TEXT NOT NULL DEFAULT '',
  source_path TEXT NOT NULL,
  created_at BIGINT NOT NULL,
  updated_at BIGINT NOT NULL,
  data_fbs BLOB NOT NULL,

  PRIMARY KEY (id, release_id)
);

CREATE INDEX idx_artefact_id ON artefact (id);
CREATE INDEX idx_artefact_release ON artefact (release_id);
CREATE INDEX idx_artefact_source_path ON artefact (source_path);

DROP TABLE desired_profile;
CREATE TABLE desired_profile (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  artefact_id TEXT NOT NULL,
  release_id TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL,
  capability_name TEXT NOT NULL,
  priority TEXT NOT NULL,
  params_json TEXT NOT NULL DEFAULT '{}',
  tags_json TEXT NOT NULL DEFAULT '{}',
  depends_on_json TEXT NOT NULL DEFAULT '[]',

  FOREIGN KEY (artefact_id, release_id) REFERENCES artefact(id, release_id) ON DELETE CASCADE,
  UNIQUE(artefact_id, release_id, name)
);

CREATE INDEX idx_desired_profile_artefact_id ON desired_profile (artefact_id);

DROP TABLE IF EXISTS gc_hold;
