#!/usr/bin/env python3
"""Run after building the p0test app. Native WebKit integration, not accessibility.

The app runs with a scratch HOME, so this Mac's real workspace list and workspaces are never touched. The first launch
has no workspace: the smoke creates one through the first-run form (B015). The second launch must reopen it.
"""
import json, os, pathlib, shutil, signal, subprocess, tempfile, time
root=pathlib.Path(__file__).resolve().parents[1]
app=root/'dist/Tiimi-Preview.app/Contents/MacOS/Tiimi'
cli=app.parent/'tk-service'
# A short base: each workspace's socket path must stay under macOS's 104-byte limit.
directory=pathlib.Path(tempfile.mkdtemp(prefix='tn',dir='/tmp'))
home=directory/'h'
registry=home/'Library/Application Support/Tiimi/workspaces.json'
def workspaces():
    return json.loads(registry.read_text())['workspaces'] if registry.exists() else []
def stop_helpers():
    for w in workspaces():
        sock=pathlib.Path(w['dir'])/'service.sock'
        found=subprocess.run(['lsof','-t',str(sock)],capture_output=True,text=True)
        for pid in set(found.stdout.split()):
            os.kill(int(pid),signal.SIGINT)
        for _ in range(100):
            if not sock.exists(): break
            time.sleep(.05)
results=[]
try:
    home.mkdir(mode=0o700)
    for phase in ['first-run','reopen-after-helper-restart']:
        result=directory/(phase+'.json')
        with (directory/(phase+'.log')).open('w') as log:
            subprocess.run([str(app)],env={**os.environ,'HOME':str(home),'TIIMI_SMOKE_RESULT':str(result)},stdout=log,stderr=log,check=True,timeout=60)
        data=json.loads(result.read_text())
        if not data.get('renderer',{}).get('ok'):
            # Say which step the page reached (the app logs each one) before failing.
            print(phase,'steps:',''.join(l for l in (directory/(phase+'.log')).open() if 'smoke' in l))
        assert 'renderer' in data,data
        r=data['renderer']
        assert r['ok'],data
        assert data['secondWindowRuntimeReady'],data
        assert r['recoveredAfterStop'],data
        assert r['createdThroughFirstRun']==(phase=='first-run'),data
        assert r['headerName']=='Smoke café',data
        assert 'Workspace mismatch' in r['staleRefused'],data
        b=r['b020'];assert b['captureShortcut']['keys']=='Ctrl+Alt+T',data
        assert b['paletteOpened'] and b['paletteFocused'] and b['captureOpened'],data
        assert b['linkOpened']==r['issue']['identifier'] and b['notFoundTitle']=='Page not found · Tiimi',data
        z=r['zoom'];assert z['width200']*2<=z['width100']+2 and z['sideways200']<=1,data
        listed=workspaces()
        first=[w for w in listed if w['key']==r['firstKey']][0]
        assert json.loads(registry.read_text())['last']==r['firstKey'],registry.read_text()
        if results:
            assert r['workspaceId']==results[0]['renderer']['workspaceId'],'the last workspace was not the one reopened'
        query=subprocess.run([str(cli),'tiimi','call',first['dir'],'issues.search'],input='{"text":"café","limit":50,"offset":0}',capture_output=True,text=True,check=True)
        rows=json.loads(query.stdout)['issues'];assert len(rows)==1,rows
        assert rows[0]['id']==r['issue']['id']
        results.append({'phase':phase,'workspacesListed':len(listed),**data})
        stop_helpers()
    out=root/'dist/native-smoke.json';out.write_text(json.dumps(results,indent=2,ensure_ascii=False)+'\n')
    print(out)
finally:
    stop_helpers()
    shutil.rmtree(directory,ignore_errors=True)
