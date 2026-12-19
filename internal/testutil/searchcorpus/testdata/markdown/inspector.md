# Type inspector

The type inspector reads Go packages and records type information for templates.

The inspector cache stores results between builds, so a warm build skips work. Delete the cache to force the inspector to load every package again.

The compiler uses inspector data to check each component template and its props.
