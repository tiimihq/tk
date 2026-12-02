//go:build p0test

package main

import (
	"encoding/json"
	"fmt"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"os"
	"sync/atomic"
	"time"
)

// Test-only native WKWebView exercise. This hook is absent from ordinary builds.
// It validates renderer/Go/socket/storage integration, not OS accessibility or IME.
func configureSmoke(app *application.App, window *application.WebviewWindow, b *Bridge) {
	updateSmoke(app, b)
	result := os.Getenv("TIIMI_SMOKE_RESULT")
	if result == "" {
		return
	}
	var secondReady atomic.Bool
	second := app.Window.NewWithOptions(application.WebviewWindowOptions{Title: "Tiimi native test — second window", Width: 700, Height: 550, URL: "/"})
	second.OnWindowEvent(events.Common.WindowRuntimeReady, func(_ *application.WindowEvent) { secondReady.Store(true) })
	// Each step the page reaches is logged, so a run that stalls says where.
	app.Event.On("tiimi:smoke-step", func(e *application.CustomEvent) { fmt.Fprintln(os.Stderr, "smoke step:", e.Data) })
	// These hooks run the shell's own paths, so the smoke covers them rather than an event the page raises itself: the
	// one macOS calls when a tiimi:// link opens Tiimi (kept, then taken by the page), and the capture shortcut's.
	app.Event.On("tiimi:smoke-open-link", func(e *application.CustomEvent) {
		if link, ok := e.Data.(string); ok {
			fmt.Fprintln(os.Stderr, "smoke: opening", link)
			b.openLink(link)
		} else {
			fmt.Fprintf(os.Stderr, "smoke: link data is %T\n", e.Data)
		}
	})
	app.Event.On("tiimi:smoke-capture", func(*application.CustomEvent) { b.capture() })
	// Text size (B022): the window's own zoom, as View › Zoom In sets it.
	app.Event.On("tiimi:smoke-zoom", func(e *application.CustomEvent) {
		if z, ok := e.Data.(float64); ok {
			window.SetZoom(z)
		}
	})
	app.Event.On("tiimi:smoke-result", func(e *application.CustomEvent) {
		raw, _ := json.MarshalIndent(map[string]any{"renderer": e.Data, "secondWindowRuntimeReady": secondReady.Load()}, "", "  ")
		os.WriteFile(result, raw, 0600)
		app.Quit()
	})
	// The script runs on every page load: the first-run screen reloads the window into the workspace it creates,
	// and the script continues there (it guards itself within one page).
	window.OnWindowEvent(events.Common.WindowRuntimeReady, func(_ *application.WindowEvent) { window.ExecJS(smokeJS) })
	go func() {
		select {
		case <-time.After(45 * time.Second):
			os.WriteFile(result, []byte(`{"ok":false,"error":"native smoke timed out"}`), 0600)
			app.Quit()
		case <-app.Context().Done():
		}
	}()
}

const smokeJS = `(async()=>{
 if(window.__tiimiSmokeStarted)return;window.__tiimiSmokeStarted=true;
 // The page already runs its own copy of the Wails runtime. Importing a second copy takes over event delivery
 // (window._wails.dispatchWailsEvent), which would cut the app off from the shell's events, so both copies get them.
 const appDispatch=window._wails&&window._wails.dispatchWailsEvent;
 const runtime=await import('/wails/runtime.js');
 const smokeDispatch=window._wails.dispatchWailsEvent;
 if(appDispatch&&appDispatch!==smokeDispatch)window._wails.dispatchWailsEvent=e=>{appDispatch(e);smokeDispatch(e)};
 const wait=async f=>{for(let n=0;n<150;n++){const value=f();if(value)return value;await new Promise(r=>setTimeout(r,100))}throw Error('UI timeout: '+document.body.innerText)};
 const step=s=>runtime.Events.Emit('tiimi:smoke-step',s);
 try {
 const sleep=ms=>new Promise(r=>setTimeout(r,ms)),setValue=(el,v)=>{Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(el,v);el.dispatchEvent(new Event('input',{bubbles:true}))};
 // B015 first run: no workspace yet. Create one through the real form; the window reloads into it and this script runs again.
 const phase=sessionStorage.getItem('tiimi-smoke')||'';
 await wait(()=>document.body.innerText.includes('Start a workspace.')||[...document.querySelectorAll('button')].find(b=>b.textContent.includes('NEW ISSUE')&&!b.disabled));
 if(document.body.innerText.includes('Start a workspace.')){
  if(phase==='created')throw Error('the window did not enter the workspace it created: '+document.body.innerText.slice(0,300));
  if(document.querySelector('nav'))throw Error('the first-run screen shows the workspace tabs');
  sessionStorage.setItem('tiimi-smoke','created');
  setValue(document.querySelector('input[placeholder="Engineering"]'),'Smoke café');await sleep(100);
  [...document.querySelectorAll('button')].find(b=>b.textContent==='CREATE').click();
  return;
 }
 const createdHere=phase==='created';sessionStorage.removeItem('tiimi-smoke');
 const create=await wait(()=>[...document.querySelectorAll('button')].find(b=>b.textContent.includes('NEW ISSUE')&&!b.disabled));await new Promise(r=>setTimeout(r,500));
 const headerName=(await wait(()=>document.querySelector('.workspace-name')?.textContent)).trim();
 if(createdHere&&location.hash!=='#/issues')throw Error('entering a workspace did not start at the issue list: '+location.hash);
 // Decide whether to create only once the list has loaded and says how many issues it has; a fixed pause raced it.
 await wait(()=>/\b\d+ issues?\b/.test(document.querySelector('.summary')?.textContent||''));
 if(![...document.querySelectorAll('.row')].some(r=>r.textContent.includes('Native smoke: café 日本語'))){create.click();
 const input=await wait(()=>document.querySelector('input:not([type=search])'));
 Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(input,'Native smoke: café 日本語');input.dispatchEvent(new Event('input',{bubbles:true}));
 await new Promise(r=>setTimeout(r,100));document.querySelector('form').requestSubmit();
 await wait(()=>[...document.querySelectorAll('.row')].find(r=>r.textContent.includes('Native smoke: café 日本語')));
 }
 step('issue-created');
 const hello=await runtime.Call.ByName('main.Bridge.Call',{protocol:1,workspaceId:'',method:'hello',input:{}});
 const found=await runtime.Call.ByName('main.Bridge.Call',{protocol:1,workspaceId:hello.result.workspaceId,method:'issues.search',input:{text:'café',limit:50,offset:0}});
 if(found.error||found.result.issues.length!==1)throw Error(JSON.stringify(found));
 const changes=await runtime.Call.ByName('main.Bridge.Call',{protocol:1,workspaceId:hello.result.workspaceId,method:'changes',input:{after:'0'}});
 if(changes.error||changes.result.length!==1)throw Error(JSON.stringify(changes));
 step('searched');
 // Reconnect: stop the helper through the bridge, prove it is gone (control calls never restart it),
 // then make an ordinary call and require the shell to bring the service back with the data intact.
 const ws=hello.result.workspaceId,call=(method,input)=>runtime.Call.ByName('main.Bridge.Call',{protocol:1,workspaceId:ws,method,input});
 const stopped=await call('service.shutdown',{});if(stopped.error)throw Error(JSON.stringify(stopped));
 let gone=false;for(let n=0;n<200&&!gone;n++){const st=await call('service.status',{});gone=!!st.error&&st.error.code==='service_unavailable';if(!gone)await new Promise(r=>setTimeout(r,50))}
 if(!gone)throw Error('service did not stop');
 const again=await call('issues.search',{text:'café',limit:50,offset:0});
 if(again.error||again.result.issues.length!==1)throw Error('no recovery: '+JSON.stringify(again));
 const hello2=await call('hello',{});
 if(hello2.error||!hello2.result.instanceId||hello2.result.instanceId===hello.result.instanceId||hello2.result.workspaceId!==ws)throw Error('service was not restarted: '+JSON.stringify(hello2));
 step('reconnected');
 // B015: a second workspace through the bridge; a request still stamped for the first is refused; switch back.
 const listed=await call('desktop.workspaces',{});if(listed.error||!listed.result.current)throw Error(JSON.stringify(listed));
 const firstKey=listed.result.current.key;
 const second=await call('desktop.create',{name:'Smoke second'});if(second.error||second.result.current.name!=='Smoke second'||second.result.current.key===firstKey)throw Error(JSON.stringify(second));
 const stale=await call('issues.search',{text:'café',limit:50,offset:0});
 if(!stale.error||!/Workspace mismatch/.test(stale.error.message))throw Error('a request for the other workspace was answered: '+JSON.stringify(stale));
 const back=await call('desktop.switch',{key:firstKey});if(back.error||back.result.current.key!==firstKey)throw Error(JSON.stringify(back));
 const hello3=await call('hello',{});if(hello3.error||hello3.result.workspaceId!==ws)throw Error('switching back reached another workspace: '+JSON.stringify(hello3));
 const again2=await call('issues.search',{text:'café',limit:50,offset:0});if(again2.error||again2.result.issues.length!==1)throw Error(JSON.stringify(again2));
 step('workspaces-switched');
 // B020 in the real window: the capture shortcut reports whether macOS gave it, ⌘K opens the palette, the menu's events
 // reach the window through the runtime, a tiimi:// link opens an issue, and an unknown address says so.
 const cap=await call('desktop.capture_status',{});if(cap.error||!cap.result.capture||cap.result.capture.keys!=='Ctrl+Alt+T')throw Error('capture status: '+JSON.stringify(cap));
 const esc=()=>{const d=document.querySelector('[role=dialog]');(d.querySelector('input,textarea,button')||d).dispatchEvent(new KeyboardEvent('keydown',{key:'Escape',bubbles:true}))};
 step('capture-status');
 document.body.dispatchEvent(new KeyboardEvent('keydown',{key:'k',metaKey:true,bubbles:true}));
 await wait(()=>document.querySelector('[role=dialog][aria-label="Command palette"]'));
 const paletteFocused=document.activeElement?.getAttribute('role')==='combobox';
 esc();await wait(()=>!document.querySelector('[role=dialog]'));
 step('palette');
 const ident=found.result.issues[0].identifier;
 runtime.Events.On('tiimi:link',()=>step('page heard the link event'));
 runtime.Events.Emit('tiimi:smoke-open-link','tiimi://issue/'+ident.toLowerCase());
 await wait(()=>location.hash==='#/issues/'+ident);
 step('link-followed');
 runtime.Events.Emit('tiimi:smoke-capture');
 await wait(()=>document.querySelector('[role=dialog][aria-label="Capture an issue"]'));
 esc();await wait(()=>!document.querySelector('[role=dialog]'));
 step('capture-opened');
 location.hash='#/no-such-page';await wait(()=>document.body.innerText.includes('There is no page here.'));
 const notFoundTitle=document.title;
 location.hash='#/issues';await wait(()=>document.title==='Issues · Tiimi');
 step('not-found');
 // B022: at 200% the page reflows to half the width without scrolling sideways; back to 100% afterwards.
 const w1=innerWidth;runtime.Events.Emit('tiimi:smoke-zoom',2);
 await wait(()=>innerWidth<=Math.round(w1/2)+1);await sleep(300);
 const zoom={width100:w1,width200:innerWidth,sideways200:document.documentElement.scrollWidth-document.documentElement.clientWidth};
 runtime.Events.Emit('tiimi:smoke-zoom',1);await wait(()=>innerWidth===w1);
 step('zoomed');
 const b020={captureShortcut:cap.result.capture,paletteOpened:true,paletteFocused,linkOpened:ident,captureOpened:true,notFoundTitle};
 await document.fonts.ready;
 runtime.Events.Emit('tiimi:smoke-result',{ok:true,b020,zoom,recoveredAfterStop:true,createdThroughFirstRun:createdHere,headerName,workspaceId:ws,firstKey,workspaces:back.result.workspaces.length,staleRefused:stale.error.message,issue:found.result.issues[0],changes:changes.result,headingFont:getComputedStyle(document.querySelector('h1')).fontFamily,bodyFont:getComputedStyle(document.body).fontFamily,fontsLoaded:document.fonts.check('600 38px Caveat'),nativeWebview:true});
 }catch(error){runtime.Events.Emit('tiimi:smoke-result',{ok:false,error:String(error)})}
})();`
