# Private local metadata backups

Linux CLI, never exposed by the Web UI or the station listener. No network or provider requests. Run as the account owning the data, with an existing private (0700) destination directory outside the state tree. Use a new filename; existing archives are never replaced.

    go build -o /tmp/yagpt-backup ./cmd/yagpt-backup
    /tmp/yagpt-backup create /path/to/state /private/backups/core-01.yabackup
    /tmp/yagpt-backup inspect /private/backups/core-01.yabackup
    /tmp/yagpt-backup restore-dry-run /private/backups/core-01.yabackup /path/to/target

The archive stores notes (including lists), alarms, reminders, playlists and speech settings if present. A separate inventory contains only existing media IDs, titles and audio sizes, not audio bytes. All filenames are fixed; the program never crawls the state tree. Credentials, device tokens, revoked-device registry, OAuth sessions, HA configuration, radio addresses, user location, queued jobs, logs, voices and model weights are excluded. Inline free text such as notes and reminders may itself be sensitive. This is **not an encrypted backup**; keep it private and use separate encrypted storage for any off-host transfer.

Source files must be owned, regular, private and singly linked; the CLI rejects symlinks in path components and rejects oversized or invalid JSON. Publication is atomic with no replacement and uses mode 0600. Inspection verifies each embedded payload against its declared length and SHA-256. These hashes detect damage, not malicious replacement: someone able to rewrite the archive can recompute them. Inspection does not print contents or titles.

A backup is a bounded **per-file** snapshot, not an atomic transaction across multiple files. For coordinated disaster recovery, take a quiesced backup using your existing maintenance procedure. Restore dry-run reports only missing/different/identical names and never writes to the target or replays alarms. There is deliberately no restore/apply command. This is not a full device image, cannot reconstruct media audio, and will not restore external accounts or authentication.
