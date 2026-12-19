INSERT INTO artefact (id, release_id, source_path, created_at, updated_at, data_fbs)
VALUES ('assets/hero.png', 'rel-1', 'assets/hero.png', 1700000000, 1700000000, x'1000000000000a000c00040008000a000000');

INSERT INTO desired_profile (artefact_id, release_id, name, capability_name, priority)
VALUES ('assets/hero.png', 'rel-1', 'thumb', 'image-transform', 'WANT');

INSERT INTO variant (artefact_id, release_id, variant_id, storage_key, storage_backend_id, mime_type, size_bytes, status, created_at)
VALUES ('assets/hero.png', 'rel-1', 'source', 'blobs/hero', 'local', 'image/png', 2048, 'READY', 1700000000);

INSERT INTO variant_tag (artefact_id, release_id, variant_id, tag_key, tag_value)
VALUES ('assets/hero.png', 'rel-1', 'source', 'mimeType', 'image/png');

INSERT INTO variant_chunk (artefact_id, release_id, variant_id, chunk_id, storage_key, storage_backend_id, size_bytes, sequence_number, mime_type, created_at)
VALUES ('assets/hero.png', 'rel-1', 'source', 'chunk-0', 'blobs/hero/0', 'local', 10, 0, 'video/mp2t', 1700000000);

INSERT INTO release_lease (release_id, publish_digest, state, first_seen_at, published_at, heartbeat_at)
VALUES ('rel-1', 'flatbuffers-era-digest', 'published', 1700000000, 1700000000, 1700000000);

INSERT INTO blob_reference (storage_key, storage_backend_id, ref_count, content_hash, size_bytes, created_at, last_referenced_at)
VALUES ('blobs/hero', 'local', 1, 'hash-hero', 2048, 1700000000, 1700000000);
