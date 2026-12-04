#!/usr/bin/env python3
"""Run a disposable local Commander + real collector demo."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

PLUGIN = Path(__file__).resolve().parents[1]
ROOT = PLUGIN.parents[1]
STATE = PLUGIN / '.demo'
COMPOSE = ['docker', 'compose', '-f', 'docker-compose.yaml', '-f', 'compose.demo.yaml']


def run(*args, **kwargs):
    return subprocess.run(args, cwd=PLUGIN, check=True, **kwargs)


def build_commander(output):
    arch = run('docker', 'version', '--format', '{{.Server.Arch}}', capture_output=True, text=True).stdout.strip()
    build_env = {**os.environ, 'GOOS': 'linux', 'GOARCH': arch, 'CGO_ENABLED': '0'}
    subprocess.run(['go', 'build', '-o', str(output), './cmd/apiserver'], cwd=ROOT, env=build_env, check=True)


def start_kind():
    cluster = os.environ.get('KIND_CLUSTER', 'kind')
    namespace = 'opamp-grafana-demo'
    release = 'commander-demo'
    chart = ROOT / 'deploy/charts/opampcommander'
    kind_assets = PLUGIN / 'demo/kind'
    grafana_image = 'opampcommander-grafana:kind-demo'
    commander_image = 'opampcommander-demo:kind-demo'
    writes = os.environ.get('GRAFANA_KIND_WRITES', '0') == '1'
    with tempfile.TemporaryDirectory(prefix='opamp-grafana-kind-') as directory:
        work = Path(directory)
        kubeconfig = str(work / 'kubeconfig')
        clusters = run('kind', 'get', 'clusters', capture_output=True, text=True).stdout.splitlines()
        if cluster not in clusters:
            run('kind', 'create', 'cluster', '--name', cluster, '--kubeconfig', kubeconfig)
        Path(kubeconfig).write_text(run('kind', 'get', 'kubeconfig', '--name', cluster,
                                       capture_output=True, text=True).stdout)
        Path(kubeconfig).chmod(0o600)
        kubectl = ['kubectl', '--kubeconfig', kubeconfig]

        image_context = work / 'commander'
        image_context.mkdir()
        build_commander(image_context / 'apiserver')
        shutil.copytree(ROOT / 'configs/apiserver/initial', image_context / 'initial')
        dockerfile = (PLUGIN / 'demo/Dockerfile').read_text()
        (image_context / 'Dockerfile').write_text(dockerfile + '\nCOPY initial/ /etc/opampcommander/initial/\n')
        run('docker', 'build', '--provenance=false', '-t', commander_image, str(image_context))
        run('make', 'image', f'IMAGE={grafana_image}')
        run('kind', 'load', 'docker-image', commander_image, grafana_image, '--name', cluster)

        run(*kubectl, 'apply', '--server-side', '-k', str(ROOT / 'operator/config/crd'))
        resources = ['agentgroups', 'remoteconfigs', 'remoteconfigschemas', 'endpoints', 'agentpackages']
        run(*kubectl, 'wait', '--for=condition=Established', '--timeout=60s',
            *(f'crd/{name}.opampcommander.io' for name in resources))
        ns = run(*kubectl, 'create', 'namespace', namespace, '--dry-run=client', '-o', 'json', capture_output=True).stdout
        run(*kubectl, 'apply', '-f', '-', input=ns)
        kubectl += ['--namespace', namespace]
        verbs = 'get,list,create,patch,delete' if writes else 'get,list'
        role = run(*kubectl, 'create', 'role', 'commander-grafana-demo-reader', f'--verb={verbs}',
                   '--resource=' + ','.join(f'{name}.opampcommander.io' for name in resources),
                   '--dry-run=client', '-o', 'json', capture_output=True).stdout
        run(*kubectl, 'apply', '-f', '-', input=role)
        run(*kubectl, 'apply', '-f', str(kind_assets / 'resources.yaml'))

        run('make', '-C', str(ROOT), 'helm-deps')
        allow_writes = r'grafana.datasources.opampcommander\.yaml.datasources[0].jsonData.allowWrites'
        run('helm', 'upgrade', '--install', release, str(chart), '--kubeconfig', kubeconfig,
            '--namespace', namespace, '-f', str(kind_assets / 'values.yaml'),
            '--set', f'{allow_writes}={str(writes).lower()}')
        # The local tags are stable so follow-up builds replace the running pods.
        deployments = ['deployment/commander-grafana', 'deployment/commander-demo-apiserver']
        run(*kubectl, 'rollout', 'restart', *deployments)
        run(*kubectl, 'rollout', 'status', *deployments, '--timeout=3m')
        run(*kubectl, 'rollout', 'status', 'deployment/commander-demo-collector', '--timeout=90s')

        port = os.environ.get('GRAFANA_PORT', '3300')
        print(f'Commander: http://127.0.0.1:{port}/a/minukdev-opampcommander-app', flush=True)
        print(f'Grafana login: admin. Get the password with kubectl --kubeconfig {kubeconfig} -n {namespace} '
              "get secret commander-grafana -o go-template='{{index .data \"admin-password\" | base64decode}}'", flush=True)
        run(*kubectl, 'port-forward', 'service/commander-grafana', f'{port}:80')


def main():
    action = sys.argv[1] if len(sys.argv) > 1 else 'start'
    if action in ('stop', 'logs'):
        if STATE.exists():
            run(*COMPOSE, *(['down'] if action == 'stop' else ['logs', '--tail=100', '-f']))
        return
    if action == 'kind':
        start_kind()
        return
    if action != 'start':
        raise SystemExit('Usage: run.py [start|kind|stop|logs]')
    STATE.mkdir(mode=0o700, exist_ok=True)
    build_commander(STATE / 'apiserver')
    run(*COMPOSE, 'up', '-d', '--build', '--force-recreate', 'commander', 'collector-a', 'collector-b')
    address = 'http://127.0.0.1:' + os.environ.get('COMMANDER_DEMO_PORT', '3301')
    request = address + '/api/v1/namespaces/default/agents?limit=100'
    for _ in range(60):
        try:
            with urllib.request.urlopen(request, timeout=5) as response:
                agents = json.load(response)['items']
        except (urllib.error.URLError, TimeoutError):
            time.sleep(1)
            continue
        if len([agent for agent in agents if agent['status']['connected']]) >= 2:
            break
        time.sleep(1)
    else:
        raise SystemExit('Demo collectors did not connect. Run make grafana-demo-logs.')
    # Keep a real disconnected record visible, while reducing the demo's memory use.
    run(*COMPOSE, 'stop', 'collector-b')
    run(*COMPOSE, 'up', '-d', '--wait', '--force-recreate', '--no-deps', 'grafana')
    port = os.environ.get('GRAFANA_PORT', '3300')
    print(f'Fleet demo: http://127.0.0.1:{port}/a/minukdev-opampcommander-app', flush=True)
    print('Two real collectors connect to the private demo backend.', flush=True)


if __name__ == '__main__':
    main()
