-- piko.query(name: InsertDesiredProfile, command: exec)
INSERT INTO desired_profile (artefact_id, release_id, name, capability_name, priority, profile_pwk)
VALUES (?, ?, ?, ?, ?, ?);

-- piko.query(name: DeleteDesiredProfilesForArtefact, command: exec)
DELETE FROM desired_profile WHERE artefact_id = ? AND release_id = ?;
