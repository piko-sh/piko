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

-- Pre-1.0 hard cut from the FlatBuffers artefact payload (data_fbs) to the Periwinkle
-- payload (data_pwk). FlatBuffers support has been removed so old payloads cannot be read
-- any more; every artefact layer is discarded and each release must be republished.
--
-- BLOB GC HOLD:
-- Resetting ref_count = 0 and removing every layer would let blob garbage collection
-- treat live blobs as unreferenced and delete them before the releases republish. The
-- migration therefore records a hold in gc_hold. While a hold is younger than the
-- configured grace period, blob garbage collection skips both GC hints and the orphan
-- sweep, so every running release can republish first.
--
-- RUNTIME-LAYER DATA LOSS:
-- This migration clears both build-published release layers and runtime-layer rows
-- (release_id = ''). Runtime-generated variants and their projections are discarded and
-- will be regenerated on demand after republishing.
--
-- The projection tables are cleared explicitly rather than through ON DELETE CASCADE, so
-- the migration does not depend on foreign key enforcement being on. Release leases are
-- cleared because a published lease with no layers behind it would stop the release from
-- being republished. Blob reference counts are reset to zero, because the layers that
-- held those references are gone; the rows are kept so the blobs stay known and a
-- republish counts its references from zero again.
DELETE FROM variant_chunk;
DELETE FROM variant_tag;
DELETE FROM variant;
DELETE FROM desired_profile;
DELETE FROM artefact;
DELETE FROM release_lease;
UPDATE blob_reference SET ref_count = 0;

-- Rebuild the empty artefact table so data_pwk is NOT NULL without a dummy default,
-- matching the PostgreSQL schema and preserving all constraints and indexes from 001.
DROP TABLE artefact;
CREATE TABLE artefact (
  id TEXT NOT NULL,
  release_id TEXT NOT NULL DEFAULT '',
  source_path TEXT NOT NULL,
  created_at BIGINT NOT NULL,
  updated_at BIGINT NOT NULL,
  data_pwk BLOB NOT NULL,

  PRIMARY KEY (id, release_id)
);

CREATE INDEX idx_artefact_id ON artefact (id);
CREATE INDEX idx_artefact_release ON artefact (release_id);
CREATE INDEX idx_artefact_source_path ON artefact (source_path);

-- Desired profile settings move from JSON text columns to a Periwinkle payload.
DROP TABLE desired_profile;
CREATE TABLE desired_profile (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  artefact_id TEXT NOT NULL,
  release_id TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL,
  capability_name TEXT NOT NULL,
  priority TEXT NOT NULL,
  profile_pwk BLOB NOT NULL,

  FOREIGN KEY (artefact_id, release_id) REFERENCES artefact(id, release_id) ON DELETE CASCADE,
  UNIQUE(artefact_id, release_id, name)
);

CREATE INDEX idx_desired_profile_artefact_id ON desired_profile (artefact_id);

CREATE TABLE IF NOT EXISTS gc_hold (
  reason TEXT NOT NULL PRIMARY KEY,
  held_since BIGINT NOT NULL
);

INSERT INTO gc_hold (reason, held_since)
VALUES ('periwinkle-republish', CAST(strftime('%s', 'now') AS INTEGER))
ON CONFLICT (reason) DO UPDATE SET held_since = excluded.held_since;
