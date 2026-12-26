#!/usr/bin/env python3
"""Offline tests for the wake service. No recordings or network access required."""
import importlib.util
import io
import json
from pathlib import Path
import subprocess
import sys
import unittest
import unittest.mock
import wave

import numpy as np

HERE = Path(__file__).resolve().parent
SCRIPT = HERE / "wake-tflite.py"
spec = importlib.util.spec_from_file_location("wake_tflite", SCRIPT)
wake = importlib.util.module_from_spec(spec)
spec.loader.exec_module(wake)


class WakeTests(unittest.TestCase):
    def test_station_classes_with_and_without_filler(self):
        names = "gemini,gpt,stop,snooze,resume"
        mapping = wake.class_map(6, names, "", "")
        self.assertEqual(mapping, dict(enumerate(names.split(","), 1)))
        self.assertEqual(wake.class_map(6, "filler," + names, "2=gemini", "")[2], "gemini")
        self.assertEqual(wake.class_map(6, "", "1=gemini", ""), {1: "gemini"})
        self.assertEqual(wake.class_map(1, "", "", "gemini"), {0: "gemini"})
        self.assertEqual(wake.class_map(1, "", "0=gpt", "gemini"), {0: "gpt"})
        for args in [(6, "one,two", "", ""), (6, "", "6=gpt", ""), (1, "", "", "")]:
            with self.assertRaises(ValueError):
                wake.class_map(*args)

    def test_thresholds(self):
        self.assertEqual(wake.class_cutoffs(3, .5, ".3,.7"), [.5, .3, .7])
        self.assertEqual(wake.class_cutoffs(3, .5, ".3"), [.3] * 3)
        for bad in ["0", "-1", "nan", "1.1", "1,,1", "0.5,0.6,0.7,0.8"]:
            with self.assertRaises(ValueError):
                wake.class_cutoffs(3, .5, bad)

    def test_decision_is_mapped_and_does_not_activate_a_miss(self):
        # The highest peak can be filler, unmapped, or below its own threshold.
        scores = np.array([[.999, .6, .1, .0], [.2, .0, .7, .8]])
        mapping = {1: "gemini", 2: "gpt"}
        result = wake.decide(scores, mapping, [.5, .6, .75, .5])
        self.assertEqual((result["kind"], result["class"]), ("gemini", 1))
        miss = wake.decide(scores, mapping, [.5, .8, .75, .5])
        self.assertEqual((miss["kind"], miss["class"], miss["score"], miss["threshold"]),
                         ("", 2, .7, .75))
        micro = wake.decide(np.array([[.97]]), {0: "gemini"}, [.97], True)
        self.assertEqual(micro["kind"], "gemini")
        self.assertEqual(wake.decide([], mapping, [.5] * 4)["kind"], "")

    def test_short_and_truncated_wav(self):
        buf = io.BytesIO()
        with wave.open(buf, "wb") as w:
            w.setparams((1, 2, 16000, 0, "NONE", ""))
            w.writeframes(bytes(320))
        self.assertEqual(wake.fbank(wake.read_wav(buf.getvalue())).shape, (0, 40))
        with self.assertRaises(ValueError):
            wake.read_wav_pcm(buf.getvalue()[:-2])

    def test_question_timing_excludes_pre_roll_and_silence(self):
        with unittest.mock.patch.object(wake, "SMOOTH", 5):
            scores = np.zeros((120, 6), np.float32)
            scores[85:90, 1] = .8
            match = wake.decide(scores, {1: "gemini"}, [.5] * 6)
            pcm = np.zeros((140, 160), "<i2")
            pcm[30:92] = 300
            timing = wake.name_timing(pcm.tobytes(), scores, match)
            self.assertEqual(timing, {"name_ms": 620, "tail_ms": 0})
            pcm[95:117] = 300
            self.assertEqual(wake.name_timing(pcm.tobytes(), scores, match)["tail_ms"], 220)
            self.assertEqual(wake.name_timing(pcm.tobytes(), scores, {"kind": "stop"}), {})

    def test_idle_latches_name_and_ring_keeps_stop(self):
        # A later and louder command is part of the question, not a local action.
        samples = np.zeros((205, 160), "<i2")
        samples[30:95] = 300
        samples[108:175] = 300
        scores = np.zeros((198, 6), np.float32)
        scores[85:92, 1] = .70
        scores[158:168, 3] = .97
        mapping = {1: "gemini", 2: "gpt", 3: "stop", 4: "snooze", 5: "resume"}
        def recognize(mode):
            return wake.station_decision(samples.tobytes(), scores, mapping, [.5] * 6, False, mode)
        with unittest.mock.patch.object(wake, "SMOOTH", 5):
            out = recognize("idle")
            self.assertEqual(out["kind"], "gemini")
            self.assertAlmostEqual(out["score"], .70, places=5)
            self.assertEqual(out["name_ms"], 620)
            self.assertGreaterEqual(out["tail_ms"], 200)
            self.assertEqual(recognize("ring")["kind"], "stop")
            self.assertEqual(recognize("")["kind"], "stop")  # old clients
            scores[32:36, 2] = .49
            scores[150:162, 2] = .99
            self.assertEqual(recognize("idle")["kind"], "gemini")
            self.assertEqual(recognize("ring")["kind"], "stop")
            scores[:, 3] = 0
            self.assertEqual(recognize("ring")["kind"], "")
            scores[:, 1] = 0
            self.assertEqual(recognize("idle")["kind"], "")
            scores[85:92, 1] = .70
            samples[:] = 0
            self.assertEqual(recognize("idle")["kind"], "")

    def test_pinned_defaults_do_not_override_explicit_settings(self):
        model = HERE / "wake-custom/model.tflite"
        self.assertTrue(wake.bundled_model(model))
        self.assertFalse(wake.bundled_model(SCRIPT))
        def probe(*args):
            return json.loads(subprocess.check_output(
                [sys.executable, str(SCRIPT), "--model", str(model), *args], env={}))
        cfg = probe()
        self.assertEqual(cfg["mapping"], {"1": "gemini", "2": "gpt", "3": "stop",
                                          "4": "snooze", "5": "resume"})
        self.assertEqual(cfg["thresholds"], [.5, .5, .55, .5, .4, .7])
        self.assertEqual(cfg["smooth"], 5)
        cfg = probe("--map", "1=gemini", "--smooth", "9", "--threshold", ".8")
        self.assertEqual(cfg["mapping"], {"1": "gemini"})
        self.assertEqual(cfg["thresholds"], [.8] * 6)
        self.assertEqual(cfg["smooth"], 9)

    def test_documented_model_options(self):
        model = str(HERE / "wake-custom/model.tflite")
        args = ["--classes", "gemini,gpt,stop,snooze,resume", "--smooth", "5",
                "--thresholds", "0.5,0.55,0.5,0.4,0.7"]
        def run(*selector):
            return json.loads(subprocess.check_output([sys.executable, str(SCRIPT), *selector, *args]))
        result = run("--model", model)
        self.assertEqual(run(model), result)
        self.assertEqual(result["mapping"]["5"], "resume")
        self.assertEqual(result["smooth"], 5)
        self.assertEqual(result["thresholds"][4], .4)


if __name__ == "__main__":
    unittest.main()
