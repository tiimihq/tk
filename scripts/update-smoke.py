#!/usr/bin/env python3
"""A real self-update, end to end (B050), on this Mac with nothing published.

Builds release 1.0.0 and 1.1.0 of a test-only app (its own bundle identifier, no tiimi:// links, its data folder built
in), serves 1.1.0's signed manifest from 127.0.0.1, and runs 1.0.0 from a scratch "Applications" folder. 1.0.0 checks,
downloads, verifies and restarts into 1.1.0 through the Wails updater, which swaps the app and relaunches it through
macOS; 1.1.0 must then replace 1.0.0's workspace service with its own. Then 1.2.0 is published with its zip altered after
signing, and 1.1.0 must refuse it and stay as it is.

Nothing here touches this Mac's real Tiimi folders: the relaunched app gets macOS's environment, not ours, so the
folder is part of the build. Ad-hoc signed: Developer ID signing and notarization are not exercised.
"""
import functools, http.server, json, os, pathlib, plistlib, shutil, signal, subprocess, tempfile, threading, time

root = pathlib.Path(__file__).resolve().parents[1]
base = pathlib.Path(tempfile.mkdtemp(prefix='tu', dir='/tmp'))  # short: the workspace socket path is limited
home, feed, apps = base / 'h', base / 'feed', base / 'Applications'
for d in (home, feed, apps):
    d.mkdir(mode=0o700)
key = base / 'update.key'
lsregister = '/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister'

server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), functools.partial(http.server.SimpleHTTPRequestHandler, directory=str(feed)))
server.RequestHandlerClass.log_message = lambda *a: None
threading.Thread(target=server.serve_forever, daemon=True).start()
manifest_url = f'http://127.0.0.1:{server.server_address[1]}/preview.json'


def build(version, first=False):
    out = base / ('out-' + version)
    env = {**os.environ, 'VERSION': version, 'CHANNEL': 'preview', 'FEED': manifest_url, 'UPDATE_KEY_FILE': str(key),
           'ARCH': 'native', 'TAGS': 'p0test', 'UPDATE_SMOKE_BASE': str(home), 'OUT': str(out)}
    if not first:
        env['SKIP_FRONTEND'] = '1'
    subprocess.run(['sh', 'scripts/release-desktop.sh'], cwd=root, env=env, check=True, stdout=subprocess.DEVNULL)
    return out / f'Tiimi-preview-{version}.zip', out / 'preview.json'


def publish(zip_path, manifest):
    shutil.copy(zip_path, feed / zip_path.name)
    shutil.copy(manifest, feed / 'preview.json')


def launch(app, log):
    """Starts the app as a child and reaps it when it exits. A child nobody waits for stays a zombie, which the update
    helper (waiting for its parent process to be gone) would see as still running; launchd reaps for real users."""
    proc = subprocess.Popen([str(app / 'Contents/MacOS/Tiimi')], env={**os.environ, 'HOME': str(home)}, stdout=open(log, 'w'), stderr=subprocess.STDOUT)
    threading.Thread(target=proc.wait, daemon=True).start()
    return proc


def wait_for(path, seconds=240):
    deadline = time.time() + seconds
    while time.time() < deadline:
        if path.exists():
            time.sleep(0.3)  # written in one call; give it a moment to land
            return json.loads(path.read_text())
        time.sleep(0.25)
    raise AssertionError(f'{path.name} never appeared; see {base}')


def installed_version(app):
    return plistlib.loads((app / 'Contents/Info.plist').read_bytes())['CFBundleShortVersionString']


def stop_services():
    for sock in home.glob('**/service.sock'):
        found = subprocess.run(['lsof', '-t', str(sock)], capture_output=True, text=True)
        for pid in set(found.stdout.split()):
            os.kill(int(pid), signal.SIGINT)


app = apps / 'Tiimi Update Smoke.app'
ok = False
try:
    subprocess.run(['go', 'run', './cmd/tiimi-release', 'keygen', str(key)], cwd=root, check=True, stdout=subprocess.DEVNULL)
    z1, _ = build('1.0.0', first=True)
    z2, m2 = build('1.1.0')
    z3, m3 = build('1.2.0')
    subprocess.run(['ditto', '-x', '-k', str(z1), str(apps)], check=True)
    assert installed_version(app) == '1.0.0'
    publish(z2, m2)

    # 1.0.0 runs, updates itself and restarts; macOS relaunches the swapped app, which reports and quits.
    launch(app, base / 'run-1.0.0.log')
    first = wait_for(home / 'launched-1.0.0.json')
    assert first['version'] == '1.0.0' and first['serviceVersion'] == '1.0.0', first
    assert first['check']['state'] == 'available' and first['check']['offer']['version'] == '1.1.0', first
    assert first['install']['state'] == 'ready' and first.get('restart') == 'requested', first
    second = wait_for(home / 'launched-1.1.0.json')
    assert second['version'] == '1.1.0', second
    assert second['app'] == str(app.resolve()) or second['app'] == str(app), second  # the same place, now the new release
    assert second['serviceVersion'] == '1.1.0', ('the old workspace service was not replaced', second)
    assert second['check']['state'] == 'up-to-date', second
    assert installed_version(app) == '1.1.0'
    assert not pathlib.Path(str(app) + '.bak').exists(), 'the swap left its backup behind'
    print('updated 1.0.0 -> 1.1.0: app swapped in place, relaunched, workspace service replaced')

    # A release whose zip was changed after signing is refused, and the app stays as it is.
    publish(z3, m3)
    with open(feed / z3.name, 'ab') as f:
        f.write(b'tampered')
    (home / 'launched-1.1.0.json').unlink()
    launch(app, base / 'run-1.1.0.log')
    third = wait_for(home / 'launched-1.1.0.json')
    assert third['check']['offer']['version'] == '1.2.0', third
    assert third['install']['state'] == 'available' and 'digest mismatch' in third['install']['error'], third
    time.sleep(2)
    assert installed_version(app) == '1.1.0'
    print('refused a tampered 1.2.0:', third['install']['error'])
    ok = True
finally:
    stop_services()
    server.shutdown()
    subprocess.run(['pkill', '-f', str(apps)], capture_output=True)
    if app.exists():
        subprocess.run([lsregister, '-u', str(app)], capture_output=True)
    if ok:
        shutil.rmtree(base, ignore_errors=True)
    else:
        print('kept for inspection:', base)
