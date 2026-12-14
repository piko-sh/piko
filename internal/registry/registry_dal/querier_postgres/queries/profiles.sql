-- piko.query(name: InsertDesiredProfile, command: exec)
INSERT INTO registry_desired_profile (artefact_id, release_id, name, capability_name, priority, profile_pwk)
VALUES ($1, $2, $3, $4, $5, $6);

-- piko.query(name: DeleteDesiredProfilesForArtefact, command: exec)
DELETE FROM registry_desired_profile WHERE artefact_id = $1 AND release_id = $2;
