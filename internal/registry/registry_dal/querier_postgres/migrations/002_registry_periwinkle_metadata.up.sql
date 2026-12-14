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
-- migration therefore records a hold in registry_gc_hold. While a hold is younger than the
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
DELETE FROM registry_variant_chunk;
DELETE FROM registry_variant_tag;
DELETE FROM registry_variant;
DELETE FROM registry_desired_profile;
DELETE FROM registry_artefact;
DELETE FROM registry_release_lease;
UPDATE registry_blob_reference SET ref_count = 0;

ALTER TABLE registry_artefact DROP COLUMN data_fbs;
ALTER TABLE registry_artefact ADD COLUMN data_pwk BYTEA NOT NULL;

-- Desired profile settings move from JSON text columns to a Periwinkle payload.
ALTER TABLE registry_desired_profile DROP COLUMN params_json;
ALTER TABLE registry_desired_profile DROP COLUMN tags_json;
ALTER TABLE registry_desired_profile DROP COLUMN depends_on_json;
ALTER TABLE registry_desired_profile ADD COLUMN profile_pwk BYTEA NOT NULL;

CREATE TABLE IF NOT EXISTS registry_gc_hold (
  reason TEXT NOT NULL PRIMARY KEY,
  held_since BIGINT NOT NULL
);

INSERT INTO registry_gc_hold (reason, held_since)
VALUES ('periwinkle-republish', CAST(EXTRACT(EPOCH FROM now()) AS BIGINT))
ON CONFLICT (reason) DO UPDATE SET held_since = excluded.held_since;
