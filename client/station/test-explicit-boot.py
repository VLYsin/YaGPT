"""Offline-only boot hook regression tests. No connection or writes to Station."""
import pathlib, subprocess, tempfile, unittest
script = pathlib.Path(__file__).with_name('S99zyagpt-wake').read_text()
lib = script.split('case "${1:-start}" in')[0]

class BootTests(unittest.TestCase):
    def shell(self, body):
        with tempfile.TemporaryDirectory() as d:
            subprocess.run(['sh','-c', lib+'\nR="$1"; D="$1"; M="$D/marker"; W="$1/mock";\n'+body, 'test', d], check=True)

    def test_inert_without_pins(self):
        self.shell('same(){ return 0; }; pins(){ return 1; }; worker x; test ! -f "$R/owned"')

    def test_revoked_during_wait(self):
        self.shell('same(){ return 0; }; pins(){ return 0; }; original(){ return 0; }; optin(){ return 1; }; worker x; test ! -f "$R/owned"')

    def test_stop_not_owner(self):
        self.shell('supervisor_pin(){ exit 7; }; stop_ours')

    def test_link_mismatch(self):
        self.shell('ln -s /other "$R/data"; ! data_link_ok "$R/data" /bkupgrade/data')

    def test_bounded_lock(self):
        self.shell('attempts=0; flock(){ [ "$1:$2" = "-n:6" ] || exit 9; attempts=$((attempts+1)); return 1; }; sleep(){ :; }; ! wait_lock 2; test "$attempts" = 3')

    def test_checksum(self):
        self.shell('printf "explicit-only-v0.8\\n" >"$M"; test "$(wc -c <"$M")" -eq 19; test "$(sha256sum "$M" | cut -d" " -f1)" = a3acbf2aaf9ba4491d6be41f4782f05fc2461a3c654d5c7eea30f4581b93cb9d')

if __name__ == '__main__': unittest.main()
