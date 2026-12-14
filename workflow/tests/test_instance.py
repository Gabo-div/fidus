import importlib.util
import json
import sys
import unittest
from pathlib import Path

spec = importlib.util.spec_from_file_location("instance", Path(__file__).parents[1] / "instance.py")
instance = importlib.util.module_from_spec(spec)
spec.loader.exec_module(instance)

RAW = {
    "id": "wf1",
    "name": "Assistant",
    "nodes": [
        {"name": "Send", "parameters": {"chatId": "123456789"}, "credentials": {"googleOAuth2Api": {"id": "cred1", "name": "me@gmail.com"}}},
    ],
    "connections": {},
    "settings": {"errorWorkflow": "wf1"},
    "shared": [{"project": {"name": "Someone <me@gmail.com>"}}],
    "staticData": {"node:Every Hour": {"recurrenceRules": []}},
    "active": True,
}
VALUES = {"TELEGRAM_CHAT_ID": "123456789", "GMAIL_CREDENTIAL_ID": "cred1", "GMAIL_CREDENTIAL_NAME": "me@gmail.com"}


class ExportTest(unittest.TestCase):
    def test_personal_values_become_placeholders_and_instance_data_is_dropped(self):
        shared = json.loads(instance.export(RAW, VALUES))
        node = shared["nodes"][0]
        self.assertEqual(node["parameters"]["chatId"], "__TELEGRAM_CHAT_ID__")
        self.assertEqual(node["credentials"]["googleOAuth2Api"], {"id": "__GMAIL_CREDENTIAL_ID__", "name": "__GMAIL_CREDENTIAL_NAME__"})
        self.assertNotIn("shared", shared)
        self.assertNotIn("staticData", shared)
        self.assertFalse(shared["active"])
        self.assertEqual(shared["settings"], {"errorWorkflow": "wf1"})

    def test_an_unlisted_email_stops_the_export(self):
        with self.assertRaises(SystemExit) as stop:
            instance.export(RAW, {"TELEGRAM_CHAT_ID": "123456789"})
        self.assertIn("me@gmail.com", str(stop.exception.code))

    def test_non_ascii_values_become_placeholders(self):
        raw = {**RAW, "nodes": [{"name": "Greet", "parameters": {"owner": "Zoë Müller-Ñúñez"}}]}
        text = instance.export(raw, {**VALUES, "OWNER_NAME": "Zoë Müller-Ñúñez"})
        self.assertNotIn("Zoë", text)
        self.assertNotIn("Zo\\u00eb", text)
        self.assertEqual(json.loads(text)["nodes"][0]["parameters"]["owner"], "__OWNER_NAME__")

    def test_a_value_left_in_the_output_stops_the_export_naming_only_its_key(self):
        values = {"OWNER_NAME": "Zoë Müller", "BOT_TOKEN": "dummy:token\\value"}
        for leaked in ('{"a": "Zoë Müller"}', '{"a": "Zo\\u00eb M\\u00fcller"}', '{"a": "x dummy:token\\\\value"}', '{"a": "dummy:token\\value"}'):
            with self.subTest(leaked=leaked), self.assertRaises(SystemExit) as stop:
                instance.check_redacted(leaked, values)
            message = str(stop.exception.code)
            self.assertTrue("OWNER_NAME" in message or "BOT_TOKEN" in message, message)
            self.assertNotIn("Zo", message)
            self.assertNotIn("dummy", message)

    def test_placeholders_and_short_values_do_not_count_as_leftovers(self):
        instance.check_redacted('{"a": "__CHAT_ID__", "b": "id 12"}', {"CHAT_ID": "CHAT", "SHORT": "12"})

    def test_import_restores_the_original_values(self):
        restored = json.loads(instance.restore(instance.export(RAW, VALUES), VALUES))
        self.assertEqual(restored["nodes"], RAW["nodes"])

    def test_import_names_every_missing_value(self):
        with self.assertRaises(SystemExit) as stop:
            instance.restore(instance.export(RAW, VALUES), {"TELEGRAM_CHAT_ID": "1"})
        self.assertIn("GMAIL_CREDENTIAL_ID, GMAIL_CREDENTIAL_NAME", str(stop.exception.code))


if __name__ == "__main__":
    sys.exit(unittest.main())
