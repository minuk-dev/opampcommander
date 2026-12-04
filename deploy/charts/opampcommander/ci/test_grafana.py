"""Render-contract checks. Run with Python 3 + PyYAML after helm dependency build."""

import pathlib
import subprocess
import unittest

import yaml

CHART = pathlib.Path(__file__).resolve().parents[1]
PREVIEW = CHART / "ci/grafana-values.yaml"
OIDC = CHART / "examples/grafana-oidc.yaml"


def render(*args):
    return subprocess.run(
        ["helm", "template", "preview", str(CHART), *args],
        text=True, capture_output=True, check=False,
    )


class GrafanaChartTest(unittest.TestCase):
    def documents(self, *args):
        result = render(*args)
        self.assertEqual(result.returncode, 0, result.stderr)
        return [doc for doc in yaml.safe_load_all(result.stdout) if doc]

    def test_default_has_no_grafana_resources(self):
        docs = self.documents("--kube-version", "1.23.0")
        self.assertTrue(docs)
        self.assertFalse(any("grafana" in doc["metadata"]["name"] for doc in docs))
        self.assertFalse(any("apps.yaml" in doc.get("data", {}) for doc in docs))
        self.assertFalse(any(doc["metadata"]["name"].endswith("-dex") for doc in docs))

    def test_upgrade_does_not_render_the_retired_dashboard(self):
        legacy = (
            "--set", "web.enabled=true",
            "--set", "web.apiUrl=https://legacy.example.org",
            "--set", "web.ingress.enabled=true",
        )
        for extra in ((), ("-f", str(PREVIEW))):
            with self.subTest(extra=extra):
                docs = self.documents(*extra, *legacy)
                components = [
                    (doc["kind"], doc["metadata"].get("labels", {}).get("app.kubernetes.io/component"))
                    for doc in docs
                ]
                self.assertNotIn("web", [component for _, component in components])
                self.assertIn(("Deployment", "apiserver"), components)
                self.assertIn(("Service", "apiserver"), components)

    def test_enabled_requires_explicit_plugin_image(self):
        for extra in ([], ["--set", "grafana.image.repository=custom"]):
            result = render("--set", "grafana.enabled=true", *extra)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("requires grafana.image.repository and grafana.image.tag", result.stderr)

    def test_preview_provisioning_and_persistence(self):
        docs = self.documents(
            "-f", str(PREVIEW), "--set", "grafana.fullnameOverride=custom-grafana",
            "--set", "grafana.persistence.enabled=true",
            "--set", "grafana.admin.existingSecret=grafana-admin",
        )
        deploy = next(d for d in docs if d["kind"] == "Deployment" and d["metadata"]["name"] == "custom-grafana")
        pod = deploy["spec"]["template"]["spec"]
        container = next(c for c in pod["containers"] if c["name"] == "grafana")
        self.assertEqual(container["image"], "docker.io/opampcommander-grafana:dev")
        self.assertFalse(pod["automountServiceAccountToken"])
        self.assertFalse(any(d["kind"] in ("ClusterRole", "ClusterRoleBinding") for d in docs))
        env = {e["name"]: e for e in container["env"]}
        self.assertEqual(env["GF_PATHS_PLUGINS"]["value"], "/opt/opampcommander/plugins")
        self.assertEqual(env["GF_SECURITY_ADMIN_PASSWORD"]["valueFrom"]["secretKeyRef"]["name"], "grafana-admin")
        self.assertFalse(any(d["kind"] == "Secret" and d["metadata"]["name"] == "custom-grafana" for d in docs))
        self.assertTrue(any("persistentVolumeClaim" in v for v in pod["volumes"]))
        self.assertFalse(any(m["mountPath"].startswith("/opt/opampcommander") for m in container["volumeMounts"]))
        mount = next(v for v in pod["volumes"] if v["name"] == "opampcommander-app")
        config = next(d for d in docs if d["kind"] == "ConfigMap" and d["metadata"]["name"] == mount["configMap"]["name"])
        self.assertEqual(yaml.safe_load(config["data"]["apps.yaml"])["apps"][0]["type"], "minukdev-opampcommander-app")
        grafana = next(d for d in docs if d["kind"] == "ConfigMap" and d["metadata"]["name"] == "custom-grafana")
        self.assertIn("[auth.anonymous]\nenabled = false", grafana["data"]["grafana.ini"])
        source = yaml.safe_load(grafana["data"]["opampcommander.yaml"])["datasources"][0]
        self.assertEqual(source["type"], "minukdev-opampcommander-datasource")
        self.assertFalse(source["editable"])
        self.assertNotIn("secureJsonData", source)

    def test_oidc_example_connects_grafana_to_chart_managed_dex(self):
        docs = self.documents("-f", str(OIDC), "--namespace", "oidc-demo",
                              "--set", "global.opampcommanderOIDC.issuerURL=https://id.example.test/dex/",
                              "--set", "global.opampcommanderOIDC.grafanaURL=https://grafana.example.test/")
        objects = {(doc["kind"], doc["metadata"]["name"]): doc for doc in docs}
        config = yaml.safe_load(objects["ConfigMap", "preview-dex"]["data"]["config.yaml"])
        self.assertEqual(config["issuer"], "https://id.example.test/dex")
        self.assertEqual(config["staticClients"][0]["redirectURIs"],
                         ["https://grafana.example.test/login/generic_oauth"])
        self.assertEqual(config["staticClients"][0]["secretEnv"], "DEX_CLIENT_SECRET")
        self.assertNotIn("secret", config["staticClients"][0])
        self.assertEqual([user["hashFromEnv"] for user in config["staticPasswords"]],
                         ["DEX_PASSWORD_HASH_0", "DEX_PASSWORD_HASH_1"])
        self.assertTrue(all("hash" not in user for user in config["staticPasswords"]))
        dex = objects["Deployment", "preview-dex"]["spec"]["template"]["spec"]
        self.assertFalse(dex["automountServiceAccountToken"])
        container = dex["containers"][0]
        self.assertEqual(container["command"], ["dex"])
        self.assertTrue(container["securityContext"]["readOnlyRootFilesystem"])
        dex_refs = {env["name"]: env["valueFrom"]["secretKeyRef"] for env in container["env"]}
        self.assertEqual(dex_refs["DEX_PASSWORD_HASH_0"]["key"], "alice-hash")
        self.assertEqual(objects["Service", "preview-dex"]["spec"]["ports"][0]["targetPort"], "https")
        grafana = objects["Deployment", "preview-grafana"]["spec"]["template"]["spec"]
        env = {entry["name"]: entry for entry in grafana["containers"][0]["env"]}
        self.assertEqual(env["GF_AUTH_GENERIC_OAUTH_CLIENT_SECRET"]["valueFrom"]["secretKeyRef"],
                         dex_refs["DEX_CLIENT_SECRET"])
        self.assertNotIn("DEX_PASSWORD_HASH_0", env)
        self.assertFalse(grafana["automountServiceAccountToken"])
        config_map = objects["ConfigMap", "preview-grafana"]["data"]
        self.assertIn("jwk_set_url = https://id.example.test/dex/keys", config_map["grafana.ini"])
        self.assertIn("root_url = https://grafana.example.test", config_map["grafana.ini"])
        source = yaml.safe_load(config_map["opampcommander.yaml"])["datasources"][0]["jsonData"]
        self.assertEqual(source["namespace"], "oidc-demo")
        self.assertTrue(source["oauthPassThru"])
        self.assertFalse(any(doc["kind"] in ("RoleBinding", "ClusterRoleBinding") for doc in docs))

    def test_oidc_requires_grafana_and_https(self):
        for extra, error in (
            (("--set", "oidc.enabled=true"), "oidc.enabled requires grafana.enabled"),
            (("-f", str(OIDC), "--set", "global.opampcommanderOIDC.issuerURL=http://dex.example.test"),
             "must use HTTPS"),
        ):
            with self.subTest(extra=extra):
                result = render(*extra)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(error, result.stderr)


if __name__ == "__main__":
    unittest.main()
