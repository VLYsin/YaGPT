#!/usr/bin/env python3
"""Offline verification rules: no Vosk libraries, subprocesses or requests."""
import contextlib
import importlib.util
import io
from pathlib import Path
import unittest
from unittest.mock import Mock, patch

spec = importlib.util.spec_from_file_location("wake_asr", Path(__file__).with_name("wake-asr.py"))
wake = importlib.util.module_from_spec(spec)
spec.loader.exec_module(wake)


class VerificationTests(unittest.TestCase):
    def test_false_names(self):
        for phrase in ("Нажимай", "Режим работы", "Гемоглобин", "Джип", "Джипси",
                       "Как дела?", "Погода", "гимнастика", "Гем", "Джем", "Продолжительность",
                       "У меня есть Gemini", "Мы говорили о джипити", "Субтитры Gemini", "Музыка",
                       "Гимни!", "Меню", "Меня", "Мени", "Замени", "Отмени", "Отмена"):
            for candidate in ("", "джемини", "джи пи ти"):
                with self.subTest(phrase=phrase, candidate=candidate):
                    self.assertEqual(wake.verified_phrase(candidate, phrase), "")

    def test_names_and_questions(self):
        for question in ("Джемини, как дела?", "Гимини, привет!", "Gemini, how are you?",
                         "Джаминичтоделаешь", "Джи мини, погода"):
            self.assertEqual(wake.verified_phrase("гемини", question), "gemini команда")
        for question in ("GPT, time?", "Джи пи ти, привет!", "Жипити, поставь таймер"):
            self.assertEqual(wake.verified_phrase("джи пи ти", question), "gpt команда")
        for name in ("Джемини", "Джимини", "Гемини", "Гемени!", "Гемини Гемини", "Gemini"):
            self.assertEqual(wake.verified_phrase("", name), "гемини")
        for name in ("GPT", "Чат GPT", "джи пи ти", "джепити"):
            self.assertEqual(wake.verified_phrase("", name), "джи пи ти")
        self.assertEqual(wake.verified_phrase("гемини", "миню"), "гемини")
        self.assertEqual(wake.verified_phrase("", "миню"), "")

    def test_commands_need_confirmation(self):
        for v, w, expected in (("стоп", "Стоп!", "стоп"), ("отмена", "Отмена", "cancel"),
                               ("стоп", "Выключи будильник!", "стоп"), ("пауза", "pause", "пауза"),
                               ("продолжи", "Таймер, продолжи", "продолжи"), ("", "пауза", ""),
                               ("джемини", "пауза", ""), ("стоп", "Стоп-кран!", ""),
                               ("пауза", "Пауза в фильме", ""), ("продолжи", "Продолжительный", "")):
            self.assertEqual(wake.verified_phrase(v, w), expected)

    def test_alarm_stop_requires_named_target(self):
        for v, w, expected in (("стоп", "Стоп!", "cancel"), ("стоп", "Останови таймер", "стоп"),
                               ("стоп будильник", "Стоп", "стоп"), ("отмена", "Отмени", "cancel"),
                               ("джемини", "Отмени!", "")):
            with self.subTest(vosk=v, verified=w), patch.object(wake, "_whisper_text", return_value=w):
                self.assertEqual(wake.classify(v, bytes(44 + 32 * 750)), expected)

    def test_unavailable_verifier_is_not_silence(self):
        stream = io.BytesIO()
        with wake.wave.open(stream, "wb") as w:
            w.setparams((1, 2, 16000, 0, "NONE", "not compressed"))
            w.writeframes(bytes(16000))
        body = stream.getvalue()
        for endpoint in ("/recognize", "/transcribe"):
            for ready in (False, True):
                h = Mock(path=endpoint, headers={"Content-Length": str(len(body))}, rfile=io.BytesIO(body))
                with patch.object(wake, "verifier_ready", return_value=ready), \
                        patch.object(wake, "recognize", return_value="гемини"), \
                        patch.object(wake, "_whisper_text", side_effect=wake.VerifierUnavailable()), \
                        contextlib.redirect_stdout(io.StringIO()):
                    wake.Handler.do_POST(h)
                h.reply.assert_called_once_with(503, {"error": "verifier_unavailable"})

    def test_skip_background_and_redact(self):
        with patch.object(wake, "_whisper_text", return_value="Джемини, приватнаяфраза") as whisper:
            for ms in (120, 1201, 2000):
                self.assertEqual(wake.classify("", bytes(44 + 32 * ms)), "")
            whisper.assert_not_called()
            log = io.StringIO()
            with contextlib.redirect_stdout(log):
                result = wake.classify_logged("гемини приватнаяфраза", bytes(44 + 32 * 750))
            self.assertNotIn("приватнаяфраза", log.getvalue() + result)
            self.assertIn("kind=gemini", log.getvalue())


if __name__ == "__main__":
    unittest.main()
