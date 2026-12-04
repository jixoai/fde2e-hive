#!/usr/bin/env python3
"""Offline unit tests for configure-stalwart.py relay helpers (no network)."""
import contextlib
import importlib.util
import io
import os
import pathlib
import tempfile
import unittest
from unittest import mock

SCRIPT = pathlib.Path(__file__).with_name("configure-stalwart.py")
SPEC = importlib.util.spec_from_file_location("configure_stalwart", SCRIPT)
configure = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(configure)


def desired_route():
    return {
        "host": "smtp.resend.com",
        "port": 465,
        "protocol": "smtp",
        "implicitTls": True,
        "allowInvalidCerts": False,
        "auth": {
            "@type": "Basic",
            "username": "resend",
            "secret": {
                "@type": "EnvironmentVariable",
                "variableName": configure.RELAY_SECRET_VARIABLE,
            },
        },
    }


def existing_route(**overrides):
    route = {
        "id": "route-id",
        "name": "resend",
        "@type": "Relay",
        "description": "unrelated description is not compared",
        "host": "smtp.resend.com",
        "port": 465,
        "protocol": "smtp",
        "implicitTls": True,
        "allowInvalidCerts": False,
        "auth": {
            "@type": "Basic",
            "username": "resend",
            "secret": {
                "@type": "EnvironmentVariable",
                "variableName": configure.RELAY_SECRET_VARIABLE,
            },
        },
    }
    route.update(overrides)
    return route


def load_test_env(**overrides):
    values = {
        "MAIL_DOMAIN": "fde2e.com",
        "MAIL_RELAY_HOST": "smtp.resend.com",
        "MAIL_RELAY_PORT": "465",
        "MAIL_RELAY_USER": "resend",
        "MAIL_RELAY_SECURITY": "implicit",
        "MAIL_ADMIN_PASSWORD": "",
    }
    values.update(overrides)
    configure.load_environment(lambda key, default="": values.get(key, default))


class FakeCall:
    def __init__(self, responses):
        self.responses = list(responses)
        self.calls = []

    def __call__(self, method, args):
        self.calls.append((method, args))
        if not self.responses:
            raise AssertionError(f"unexpected call: {method}")
        return self.responses.pop(0)


def run_ensure_relay(responses):
    fake = FakeCall(responses)
    output = io.StringIO()
    with mock.patch.object(configure, "call", fake), contextlib.redirect_stdout(output):
        configure.ensure_relay()
    return fake, output.getvalue()



class RelaySecurityTest(unittest.TestCase):
    def test_empty_defaults_to_implicit(self):
        self.assertEqual(configure.parse_relay_security(""), ("implicit", True))
        self.assertEqual(configure.parse_relay_security(None), ("implicit", True))

    def test_case_insensitive(self):
        self.assertEqual(configure.parse_relay_security(" IMPLICIT "), ("implicit", True))
        self.assertEqual(configure.parse_relay_security(" STARTTLS "), ("starttls", False))

    def test_invalid_value_is_rejected(self):
        with self.assertRaises(ValueError) as caught:
            configure.parse_relay_security("ssl")
        self.assertIn("implicit|starttls", str(caught.exception))


class RelayDriftTest(unittest.TestCase):
    def test_matching_route_is_unchanged(self):
        self.assertEqual(configure.relay_route_drift(existing_route(), desired_route()), {})

    def test_string_port_is_not_drift(self):
        self.assertEqual(
            configure.relay_route_drift(existing_route(port="465"), desired_route()), {}
        )

    def test_host_and_tls_drift(self):
        drift = configure.relay_route_drift(
            existing_route(host="old.example", implicitTls=False), desired_route()
        )
        self.assertEqual(drift["host"], "smtp.resend.com")
        self.assertIs(drift["implicitTls"], True)
        self.assertNotIn("port", drift)
        self.assertNotIn("auth", drift)

    def test_port_and_username_drift(self):
        route = existing_route(port=587)
        route["auth"] = dict(route["auth"], username="old-user")
        drift = configure.relay_route_drift(route, desired_route())
        self.assertEqual(drift["port"], 465)
        self.assertEqual(drift["auth"]["username"], "resend")
        self.assertEqual(
            drift["auth"]["secret"]["variableName"], configure.RELAY_SECRET_VARIABLE
        )

    def test_password_reference_drift(self):
        for secret in (
            {"@type": "Value", "value": "should-not-be-printed"},
            {"@type": "EnvironmentVariable", "variableName": "OLD_RELAY_PASSWORD"},
            None,
        ):
            route = existing_route()
            route["auth"] = dict(route["auth"], secret=secret)
            drift = configure.relay_route_drift(route, desired_route())
            self.assertIn("auth", drift)
            self.assertEqual(
                drift["auth"]["secret"]["variableName"],
                configure.RELAY_SECRET_VARIABLE,
            )
            self.assertNotIn("should-not-be-printed", repr(drift))

    def test_allow_invalid_certs_drift(self):
        drift = configure.relay_route_drift(
            existing_route(allowInvalidCerts=True), desired_route()
        )
        self.assertIs(drift["allowInvalidCerts"], False)


class RouteFieldsTest(unittest.TestCase):
    def test_desired_route_uses_secret_reference(self):
        fields = configure.relay_route_fields()
        self.assertEqual(
            fields["auth"]["secret"],
            {
                "@type": "EnvironmentVariable",
                "variableName": configure.RELAY_SECRET_VARIABLE,
            },
        )
        self.assertNotIn("secretValue", fields["auth"])
        self.assertNotIn("passwordValue", fields["auth"])


class MailDomainTest(unittest.TestCase):
    def test_valid_lists_are_normalized(self):
        cases = [
            ("", ["fde2e.com"]),
            ("fde2e.com", ["fde2e.com"]),
            (
                " FDE2E.com , Example.ORG , mail.example.net ",
                ["fde2e.com", "example.org", "mail.example.net"],
            ),
        ]
        for raw, want in cases:
            self.assertEqual(configure.parse_mail_domains(raw), want)

    def test_invalid_lists_are_rejected(self):
        cases = [
            "fde2e.com,",
            ",fde2e.com",
            "fde2e.com,,example.org",
            "fde2e.com,FDE2E.COM",
            "https://fde2e.com",
            "fde2e.com/path",
            "fde2e.com:25",
            "fde2e .com",
            "fde2e..com",
            "-fde2e.com",
            "fde2e-.com",
            "localhost",
            "mail.123",
            "a" * 64 + ".com",
        ]
        for raw in cases:
            with self.assertRaises(ValueError, msg=raw):
                configure.parse_mail_domains(raw)


class LoadEnvironmentTest(unittest.TestCase):
    def test_process_env_wins_and_empty_falls_back_to_file(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = os.path.join(tmp, ".env")
            with open(path, "w") as handle:
                handle.write(
                    "MAIL_DOMAIN=file.example.com\n"
                    "MAIL_RELAY_SECURITY=starttls\n"
                    "MAIL_ADMIN_PASSWORD=file-secret\n"
                )
            with mock.patch.object(configure, "ENV_PATH", path):
                with mock.patch.dict(
                    os.environ,
                    {
                        "MAIL_DOMAIN": "ENV.Example.COM",
                        "MAIL_RELAY_SECURITY": "implicit",
                        "MAIL_ADMIN_PASSWORD": "env-secret",
                    },
                    clear=True,
                ):
                    configure.load_environment()
                self.assertEqual(configure.DOMAINS, ["env.example.com"])
                self.assertEqual(configure.DOMAIN, "env.example.com")
                self.assertEqual(configure.RELAY_SECURITY, "implicit")
                self.assertEqual(configure.PASSWORD, "env-secret")

                # Empty process values fall through to the env file, matching
                # env()'s historical precedence.
                with mock.patch.dict(
                    os.environ,
                    {
                        "MAIL_DOMAIN": "",
                        "MAIL_RELAY_SECURITY": "",
                        "MAIL_ADMIN_PASSWORD": "",
                    },
                    clear=True,
                ):
                    configure.load_environment()
                self.assertEqual(configure.DOMAINS, ["file.example.com"])
                self.assertEqual(configure.RELAY_SECURITY, "starttls")
                self.assertIs(configure.RELAY_IMPLICIT_TLS, False)
                self.assertEqual(configure.PASSWORD, "file-secret")

    def test_defaults_without_env_or_file(self):
        with mock.patch.object(configure, "ENV_PATH", "/nonexistent/hive/.env"):
            with mock.patch.dict(os.environ, {}, clear=True):
                configure.load_environment()
        self.assertEqual(configure.DOMAINS, ["fde2e.com"])
        self.assertEqual(configure.DOMAIN, "fde2e.com")
        self.assertEqual(configure.RELAY_SECURITY, "implicit")
        self.assertIs(configure.RELAY_IMPLICIT_TLS, True)
        self.assertEqual(configure.PASSWORD, "")

    def test_invalid_domain_exits_before_network(self):
        with mock.patch.object(configure, "ENV_PATH", "/nonexistent/hive/.env"):
            with mock.patch.dict(
                os.environ, {"MAIL_DOMAIN": "https://fde2e.com"}, clear=True
            ):
                with self.assertRaises(SystemExit) as caught:
                    configure.load_environment()
        self.assertIn("invalid MAIL_DOMAIN", str(caught.exception))


class EnsureRelayTest(unittest.TestCase):
    def setUp(self):
        load_test_env()

    def test_creates_missing_route(self):
        fake, output = run_ensure_relay(
            [{"list": []}, {"created": {"resend": {"id": "resend"}}}]
        )
        self.assertEqual(fake.calls[0], ("x:MtaRoute/get", {}))
        method, payload = fake.calls[1]
        self.assertEqual(method, "x:MtaRoute/set")
        create = payload["create"]["resend"]
        self.assertEqual(create["@type"], "Relay")
        self.assertEqual(create["name"], "resend")
        self.assertEqual(create["host"], "smtp.resend.com")
        self.assertEqual(create["port"], 465)
        self.assertIs(create["implicitTls"], True)
        self.assertEqual(
            create["auth"]["secret"],
            {
                "@type": "EnvironmentVariable",
                "variableName": configure.RELAY_SECRET_VARIABLE,
            },
        )
        self.assertIn("relay: created", output)

    def test_unchanged_route_only_reads(self):
        fake, output = run_ensure_relay([{"list": [existing_route()]}])
        self.assertEqual(len(fake.calls), 1)
        self.assertEqual(fake.calls[0], ("x:MtaRoute/get", {}))
        self.assertIn("relay: unchanged", output)

    def test_drift_updates_only_drifted_fields(self):
        route = existing_route(host="old.example", port=587, implicitTls=False)
        route["auth"] = dict(
            route["auth"],
            username="old-user",
            secret={"@type": "Value", "value": "should-not-be-printed"},
        )
        fake, output = run_ensure_relay(
            [{"list": [route]}, {"updated": {"route-id": None}}]
        )
        method, payload = fake.calls[1]
        self.assertEqual(method, "x:MtaRoute/set")
        update = payload["update"]["route-id"]
        self.assertEqual(
            set(update), {"host", "port", "implicitTls", "auth"}
        )
        self.assertEqual(update["host"], "smtp.resend.com")
        self.assertEqual(update["port"], 465)
        self.assertIs(update["implicitTls"], True)
        self.assertEqual(update["auth"]["username"], "resend")
        self.assertEqual(
            update["auth"]["secret"],
            {
                "@type": "EnvironmentVariable",
                "variableName": configure.RELAY_SECRET_VARIABLE,
            },
        )
        self.assertIn("relay: updated", output)
        self.assertNotIn("should-not-be-printed", output)

    def test_other_route_is_not_touched(self):
        other = {
            "id": "other-id",
            "name": "other",
            "@type": "Relay",
            "host": "other.example",
        }
        fake, _ = run_ensure_relay(
            [{"list": [other]}, {"created": {"resend": {"id": "resend"}}}]
        )
        self.assertEqual(len(fake.calls), 2)
        self.assertIn("create", fake.calls[1][1])
        self.assertNotIn("update", fake.calls[1][1])
        self.assertEqual(other["host"], "other.example")

    def test_non_relay_same_name_is_refused(self):
        fake = FakeCall(
            [{"list": [{"id": "weird", "name": "resend", "@type": "Smtp"}]}]
        )
        with mock.patch.object(configure, "call", fake):
            with self.assertRaises(SystemExit) as caught:
                configure.ensure_relay()
        self.assertIn("non-Relay", str(caught.exception))
        self.assertEqual(len(fake.calls), 1)

    def test_implicit_tls_comes_from_starttls_env(self):
        load_test_env(MAIL_RELAY_SECURITY="starttls")
        fake, _ = run_ensure_relay(
            [{"list": []}, {"created": {"resend": {"id": "resend"}}}]
        )
        create = fake.calls[1][1]["create"]["resend"]
        self.assertIs(create["implicitTls"], False)


if __name__ == "__main__":
    unittest.main()
