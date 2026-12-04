#!/usr/bin/env python3
"""Offline unit tests for configure-stalwart.py relay helpers (no network)."""
import importlib.util
import pathlib
import unittest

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


if __name__ == "__main__":
    unittest.main()
