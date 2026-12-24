Optional explicit-only Mini 2 boot hook (staged, not enabled by default).
The only allowed directory symlink is root-owned /data pointing literally to
/bkupgrade/data. Both target directories and their parent / must be root-owned
and not writable by group/others. Other verified application paths must not be
symlinks. Artifact pins correspond to one measured build, not all updates.
Missing tools, changed pins, a missing private marker, busy native audio, or
an existing manual supervisor leave the normal client in place. The optional
launcher uses only flock -n with bounded retries; it does not require flock -w.
The opt-in starts the idle supervisor, not an audio capture window. Verify
actual post-boot operation and resource usage separately on the target.
