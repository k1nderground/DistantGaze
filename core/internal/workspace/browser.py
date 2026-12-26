# Embedded SSH helper. No installed agent, listener or shell command input.
import os, sys, pwd, stat, json, re, fcntl, shutil, socket, secrets, time, subprocess as sp, struct, signal
from pathlib import Path
from contextlib import contextmanager

os.umask(0o077)
uid = os.getuid()
action, expected, profile, sid, memory, cpus, version = sys.argv[1:]
home = Path(pwd.getpwuid(uid).pw_dir)
base = home / '.distantgaze-browser'
runtime = Path('/run/user') / str(uid)
live = runtime / 'dg-browser'
unit = 'distantgaze-browser.service'
profile_re = r'[A-Za-z0-9_-]{1,40}'
session_re = r'[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}'
chrome = '/usr/lib/chromium/chromium'
vnc = '/usr/bin/Xtigervnc'
python = '/usr/bin/python3'
env = dict(PATH='/usr/bin:/bin', HOME=str(home), XDG_RUNTIME_DIR=str(runtime),
           DBUS_SESSION_BUS_ADDRESS='unix:path='+str(runtime/'bus'), LANG='C.UTF-8')
def emit(**v):
    print(json.dumps(v), flush=True)

def fail(code):
    if action!='attach':
        emit(error=code)
    err=SystemExit(1)
    err.reason=code
    raise err

def private(p, create=False):
    if create:
        p.mkdir(mode=0o700, exist_ok=True)
    s=p.lstat()
    if not stat.S_ISDIR(s.st_mode) or s.st_uid!=uid or s.st_mode&0o077 or p.resolve()!=p:
        fail('UNSAFE')
    return p

def command(*args, **kw):
    return sp.run(args, env=env, stdout=sp.PIPE, stderr=sp.DEVNULL, timeout=6, **kw)

def xlib_path():
    arch={'aarch64':'aarch64-linux-gnu','x86_64':'x86_64-linux-gnu'}.get(os.uname().machine)
    if not arch:
        return None
    p=Path('/usr/lib')/arch/'libX11.so.6'
    try:
        st=p.stat()
        if st.st_uid or st.st_mode&0o022 or not stat.S_ISREG(st.st_mode):
            return None
        return p
    except OSError:
        return None

def dependency():
    for path,code in [(chrome,'CHROME_MISSING'),(vnc,'DISPLAY_MISSING'),('/usr/bin/xauth','DISPLAY_MISSING'),('/usr/bin/xrandr','DISPLAY_MISSING'),('/usr/bin/xprintidle','DISPLAY_MISSING'),('/usr/bin/systemd-run','RUNTIME_MISSING')]:
        if not os.access(path,os.X_OK):
            return code
        s=os.stat(path)
        if s.st_uid or s.st_mode&0o022:
            return 'UNSAFE'
    if not xlib_path():
        return 'DISPLAY_MISSING'
    if not (runtime/'bus').is_socket() or not Path('/sys/fs/cgroup/cgroup.controllers').exists():
        return 'RUNTIME_MISSING'
    return ''

def private_file(p, kind=stat.S_ISREG):
    s=p.lstat()
    if not kind(s.st_mode) or s.st_uid!=uid or s.st_mode&0o077:
        fail('UNSAFE')
    return s

@contextmanager
def locked():
    fd=os.open(base/'control',os.O_WRONLY|os.O_CREAT|os.O_NOFOLLOW|os.O_CLOEXEC,0o600)
    with os.fdopen(fd,'a') as lock:
        st=os.fstat(lock.fileno())
        if not stat.S_ISREG(st.st_mode) or st.st_uid!=uid or st.st_mode&0o077:
            fail('UNSAFE')
        fcntl.flock(lock,fcntl.LOCK_EX)
        yield lock

def state():
    try:
        p=live/'state'
        private_file(p)
        v=json.loads(p.read_text())
        proc=Path('/proc',str(v['pid']))
        if (type(v['pid']) is int and v['pid']>0 and proc.stat().st_uid==uid
                and re.fullmatch(session_re,v['session']) and re.fullmatch(profile_re,v['profile'])
                and re.fullmatch(r':[0-9]{1,5}',v['display']) and v['group'].endswith('/'+unit+'\n')
                and (proc/'cgroup').read_text()==v['group']):
            return v
    except FileNotFoundError:
        pass
    return {}

def process_member(pid, group, executable):
    if type(pid) is not int or pid<=0:
        return False
    p=Path('/proc')/str(pid)
    try:
        fields=dict(line.split(':',1) for line in (p/'status').read_text().splitlines() if ':' in line)
        owners=fields.get('Uid','').split()
        return (len(owners)==4 and all(owner==str(uid) for owner in owners)
                and os.readlink(p/'exe')==str(Path(executable).resolve()) and (p/'cgroup').read_text()==group)
    except (FileNotFoundError,ProcessLookupError,PermissionError):
        return False

def owned(v):
    return bool(v and process_member(v.get('browser_pid'),v['group'],chrome)
                and process_member(v.get('x_pid'),v['group'],vnc))

def authorized(v):
    if not owned(v):
        return False
    try:
        private_file(live/(v['session']+'.accepted'))
        private_file(live/(v['session']+'.rfb'),stat.S_ISSOCK)
        private_file(live/(v['session']+'.clip'),stat.S_ISSOCK)
        private_file(live/(v['session']+'.auth'))
        private(profiles/v['profile'])
        return True
    except FileNotFoundError:
        return False

def stamp(p):
    s=private(p).stat()
    return '%x-%x-%x'%(s.st_dev,s.st_ino,s.st_ctime_ns)

def listing():
    v=state()
    if not authorized(v):
        v={}
    names=[]
    for p in profiles.iterdir():
        if re.fullmatch(profile_re,p.name):
            private(p)
            names.append(p.name)
    names.sort()
    emit(profiles=names,session=v.get('session',''),profile=v.get('profile',''),remaining=v.get('remaining',0),
         memory=v.get('memory',0),cpus=v.get('cpus',0),problem=dependency(),downloads=str(downloads),uid=str(uid))

class ClipboardError(Exception):
    pass

def xclip():
    p='/usr/bin/xclip'
    if not os.access(p,os.X_OK):
        raise ClipboardError('CLIPBOARD_MISSING')
    st=os.stat(p)
    if st.st_uid or st.st_mode&0o022:
        raise ClipboardError('UNSAFE')
    return [p,'-selection','clipboard','-t','UTF8_STRING']

def clipboard_read():
    timed_out=False
    with sp.Popen(xclip()+['-o'],env=env,stdout=sp.PIPE,stderr=sp.DEVNULL) as reader:
        def deadline(*_):
            nonlocal timed_out
            timed_out=True
            reader.kill()
        previous=signal.signal(signal.SIGALRM,deadline)
        signal.alarm(4)
        try:
            data=reader.stdout.read(16385)
        finally:
            signal.alarm(0)
            signal.signal(signal.SIGALRM,previous)
            reader.kill()
    if timed_out:
        raise ClipboardError('CLIPBOARD_FAILED')
    if len(data)>16384:
        raise ClipboardError('LIMIT')
    return data

def clipboard_write(data):
    if not data or len(data)>16384 or b'\0' in data:
        raise ClipboardError('LIMIT')
    try:
        data.decode('utf8','strict')
        # The X selection owner forks inside the capped worker service,
        # not in an independent SSH process. Only stdin contains the text.
        r=sp.run(xclip()+['-i','-silent'],input=data,stdout=sp.DEVNULL,stderr=sp.DEVNULL,
                 env=env,timeout=4,start_new_session=True)
        if r.returncode or clipboard_read()!=data:
            raise ClipboardError('CLIPBOARD_FAILED')
    except (UnicodeDecodeError,sp.TimeoutExpired):
        raise ClipboardError('CLIPBOARD_FAILED')

def bounded_recv(conn,limit):
    data=bytearray()
    while True:
        part=conn.recv(min(65536,limit+1-len(data)))
        if not part:
            return bytes(data)
        data.extend(part)
        if len(data)>limit:
            raise ClipboardError('LIMIT')

def serve_clipboard(listener):
    try:
        conn,_=listener.accept()
    except BlockingIOError:
        return
    with conn:
        conn.settimeout(2)
        try:
            _,peer_uid,_=struct.unpack('3i',conn.getsockopt(socket.SOL_SOCKET,socket.SO_PEERCRED,struct.calcsize('3i')))
            if peer_uid!=uid or not accepted.exists():
                raise ClipboardError('DENIED')
            message=bounded_recv(conn,16385)
            if message==b'R':
                response={'text':clipboard_read().decode('utf8','replace')}
            elif message.startswith(b'W'):
                clipboard_write(message[1:])
                response={'written':True}
            else:
                raise ClipboardError('DENIED')
        except ClipboardError as e:
            response={'error':str(e)}
        except (OSError,ValueError,sp.SubprocessError):
            response={'error':'CLIPBOARD_FAILED'}
        try:
            conn.sendall(json.dumps(response).encode())
        except OSError:
            pass

def clipboard_proxy(message):
    # The helper has already authenticated UID, profile and accepted session.
    # The worker owns X access and the only bounded clipboard protocol.
    private_file(clip,stat.S_ISSOCK)
    try:
        with socket.socket(socket.AF_UNIX) as conn:
            conn.settimeout(12)
            conn.connect(str(clip))
            conn.sendall(message)
            conn.shutdown(socket.SHUT_WR)
            result=json.loads(bounded_recv(conn,131072))
        if 'error' in result:
            code=result['error']
            if code not in ('CLIPBOARD_MISSING','CLIPBOARD_FAILED','LIMIT','UNSAFE','DENIED'):
                fail('UNSAFE')
            fail(code)
        if message==b'R' and isinstance(result.get('text'),str):
            emit(text=result['text'])
        elif message.startswith(b'W') and result.get('written') is True:
            emit(written=True)
        else:
            fail('CLIPBOARD_FAILED')
    except (OSError,ValueError,ClipboardError):
        fail('CLIPBOARD_FAILED')

def idle():
    r=command('/usr/bin/xprintidle')
    if r.returncode:
        raise RuntimeError()
    return int(r.stdout)//1000

def renderers(group):
    count=unsafe=0
    for line in (group/'cgroup.procs').read_text().splitlines():
        p=Path('/proc')/line
        try:
            # Chromium can rewrite argv into a single space-delimited
            # setproctitle. Verify its actual executable before treating
            # that representation as flags; never parse arbitrary titles.
            if os.readlink(p/'exe')!=chrome:
                continue
            args=(p/'cmdline').read_bytes().rstrip(b'\0').split(b'\0')
            if len(args)==1:
                args=args[0].split()
            if any(a==b'--no-sandbox' or a.startswith(b'--no-sandbox=') or a.startswith(b'--remote-debugging-') for a in args):
                fail('SANDBOX_REQUIRED')
            if b'--type=renderer' not in args:
                continue
            fields=dict(x.split(':',1) for x in (p/'status').read_text().splitlines() if ':' in x)
            if not (fields['Seccomp'].strip()=='2' and fields['NoNewPrivs'].strip()=='1'
                    and len(fields['NSpid'].split())>1):
                unsafe+=1
            count+=1
        except (FileNotFoundError,ProcessLookupError):
            pass
    return count,unsafe

def no_listener(pid):
    proc=Path('/proc')/str(pid)
    sockets=set()
    for fd in (proc/'fd').iterdir():
        try:
            link=os.readlink(fd)
        except FileNotFoundError:
            continue
        if link.startswith('socket:['):
            sockets.add(link[8:-1])
    for name in ('tcp','tcp6'):
        table=proc/'net'/name
        if name=='tcp6' and not table.exists():
            continue
        with table.open() as rows:
            next(rows)
            for row in rows:
                fields=row.split()
                if fields[3]=='0A' and fields[9] in sockets:
                    return False
    return True

def browser_windows(v, resolution=None, settle=5):
    # Xvnc has no window manager. Changing RandR alone leaves Chromium's
    # top-level window at its old geometry. A normal stop sends the usual
    # WM_DELETE_WINDOW, not a process signal, so profile writes can flush.
    # Both actions target only owned Chromium windows on this private X.
    try:
        import ctypes as c
        library=xlib_path()
        if not library:
            return False
        x=c.CDLL(str(library))
    except (ImportError,OSError):
        return False
    P=c.c_void_p
    W=c.c_ulong
    I=c.c_int
    U=c.c_uint
    A=c.c_ulong
    PW=c.POINTER(W)
    PB=c.POINTER(c.c_ubyte)
    class Attr(c.Structure):
        _fields_=[('x',I),('y',I),('width',I),('height',I),('border',I),('depth',I),
                  ('visual',P),('root',W),('window_class',I),('bit_gravity',I),('win_gravity',I),
                  ('backing_store',I),('backing_planes',W),('backing_pixel',W),('save_under',I),
                  ('colormap',W),('map_installed',I),('map_state',I),('all_event_masks',c.c_long),
                  ('your_event_mask',c.c_long),('do_not_propagate_mask',c.c_long),('override_redirect',I),('screen',P)]
    class Hint(c.Structure):
        _fields_=[('name',P),('klass',P)]
    class MessageData(c.Union):
        _fields_=[('b',c.c_char*20),('s',c.c_short*10),('l',c.c_long*5)]
    class ClientMessage(c.Structure):
        _fields_=[('type',I),('serial',W),('send_event',I),('display',P),('window',W),
                  ('message_type',A),('format',I),('data',MessageData)]
    class Event(c.Union):
        _fields_=[('client',ClientMessage),('pad',c.c_long*24)]
    def sig(name,result,*args):
        fn=getattr(x,name)
        fn.restype=result
        fn.argtypes=args
        return fn
    try:
        open_display=sig('XOpenDisplay',P,c.c_char_p)
        close_display=sig('XCloseDisplay',I,P)
        screen=sig('XDefaultScreen',I,P)
        root_window=sig('XRootWindow',W,P,I)
        attributes=sig('XGetWindowAttributes',I,P,W,c.POINTER(Attr))
        tree=sig('XQueryTree',I,P,W,c.POINTER(W),c.POINTER(W),c.POINTER(PW),c.POINTER(U))
        atom=sig('XInternAtom',A,P,c.c_char_p,I)
        prop=sig('XGetWindowProperty',I,P,W,A,c.c_long,c.c_long,I,A,c.POINTER(A),c.POINTER(I),c.POINTER(W),c.POINTER(W),c.POINTER(PB))
        class_hint=sig('XGetClassHint',I,P,W,c.POINTER(Hint))
        protocols=sig('XGetWMProtocols',I,P,W,c.POINTER(PW),c.POINTER(I))
        send_event=sig('XSendEvent',I,P,W,I,c.c_long,c.POINTER(Event))
        free=sig('XFree',I,P)
        move_resize=sig('XMoveResizeWindow',I,P,W,I,I,U,U)
        sync=sig('XSync',I,P,I)
        set_error=sig('XSetErrorHandler',P,P)
    except AttributeError:
        return False
    private_file(live/(sid+'.auth'))
    os.environ['XAUTHORITY']=str(live/(sid+'.auth'))
    d=open_display(v['display'].encode('ascii'))
    if not d:
        return False
    errors=[]
    @c.CFUNCTYPE(I,P,P)
    def xerror(*_):
        errors.append(True)
        return 0
    previous=set_error(c.cast(xerror,P))
    try:
        root=root_window(d,screen(d))
        target=tuple(map(int,resolution.split('x'))) if resolution else None
        until=time.monotonic()+settle
        while time.monotonic()<until:
            # RandR and Chromium map/configure notifications may settle
            # asynchronously. Wait for the actual root/window, not guesses.
            rootattr=Attr()
            if not attributes(d,root,c.byref(rootattr)) or (target and (rootattr.width,rootattr.height)!=target):
                time.sleep(.1)
                continue
            pidatom=atom(d,b'_NET_WM_PID',1)
            cardinal=atom(d,b'CARDINAL',1)
            if not pidatom or not cardinal:
                time.sleep(.1)
                continue
            rr,pp=W(),W()
            children,n=PW(),U()
            if not tree(d,root,c.byref(rr),c.byref(pp),c.byref(children),c.byref(n)):
                return False
            try:
                if n.value>1024:
                    return False
                windows=[children[i] for i in range(n.value)]
            finally:
                if children:
                    free(children)
            candidates=[]
            for w in windows:
                wa=Attr()
                if (not attributes(d,w,c.byref(wa)) or wa.map_state!=2 or wa.window_class!=1
                        or wa.override_redirect or wa.width<640 or wa.height<400):
                    continue
                hint=Hint()
                if not class_hint(d,w,c.byref(hint)):
                    continue
                try:
                    if not hint.klass or b'chromium' not in c.string_at(hint.klass).lower():
                        continue
                finally:
                    if hint.name: free(hint.name)
                    if hint.klass: free(hint.klass)
                actual,fmt,items,after,data=A(),I(),W(),W(),PB()
                rc=prop(d,w,pidatom,0,1,0,cardinal,c.byref(actual),c.byref(fmt),c.byref(items),c.byref(after),c.byref(data))
                try:
                    if rc or not data or actual.value!=cardinal or fmt.value!=32 or items.value!=1:
                        continue
                    pid=int(c.cast(data,PW)[0])&0xffffffff
                    if not process_member(pid,v['group'],chrome):
                        continue
                    candidates.append((w,wa))
                finally:
                    if data: free(data)
            if candidates and target is None:
                wm_protocols=atom(d,b'WM_PROTOCOLS',1)
                wm_delete=atom(d,b'WM_DELETE_WINDOW',1)
                if not wm_protocols or not wm_delete:
                    return False
                sent=False
                for w,_ in candidates:
                    values,count=PW(),I()
                    if not protocols(d,w,c.byref(values),c.byref(count)):
                        continue
                    try:
                        if not values or count.value<1 or count.value>64 or wm_delete not in [values[i] for i in range(count.value)]:
                            continue
                    finally:
                        if values: free(values)
                    event=Event()
                    event.client.type=33 # X11 ClientMessage
                    event.client.send_event=1
                    event.client.display=d
                    event.client.window=w
                    event.client.message_type=wm_protocols
                    event.client.format=32
                    event.client.data.l[0]=wm_delete
                    event.client.data.l[1]=0 # CurrentTime
                    errors.clear()
                    if send_event(d,w,0,0,c.byref(event)):
                        sync(d,0)
                        sent=sent or not errors
                if sent:
                    return True
            elif candidates:
                # Largest normal browser window occupies the virtual screen;
                # don't stretch small Chromium popups or touch other windows.
                w,wa=max(candidates,key=lambda item:item[1].width*item[1].height)
                want_w,target_h=target[0]-2*wa.border,target[1]-2*wa.border
                errors.clear()
                move_resize(d,w,0,0,want_w,target_h)
                sync(d,0)
                time.sleep(.1)
                got=Attr()
                if (not errors and attributes(d,w,c.byref(got)) and got.x==0 and got.y==0
                        and want_w-2<=got.width<=want_w and target_h-2<=got.height<=target_h):
                    return True
            time.sleep(.1)
        return False
    finally:
        close_display(d)
        set_error(previous)

def worker():
    group=Path('/proc/self/cgroup').read_text()
    cg=Path('/sys/fs/cgroup')/group.strip().split('::')[-1].lstrip('/')
    if cg.name!=unit or int((cg/'memory.max').read_text())!=int(memory)*1048576:
        fail('LIMIT')
    quota,period=(cg/'cpu.max').read_text().split()
    if quota=='max' or int(quota)!=int(period)*int(cpus):
        fail('LIMIT')
    data=private(profiles/profile)
    auth=live/(sid+'.auth')
    display=':'+str(1000+secrets.randbelow(30000))
    env.update(DISPLAY=display,XAUTHORITY=str(auth),XDG_CACHE_HOME=str(data/'cache'))
    processes=[]
    listener=None
    browser=None
    normal_close=False
    desktop=live/(sid+'.desktop')
    def spawn(*args,environment=None,dedicated=False):
        p=sp.Popen(args,stdin=sp.DEVNULL,stdout=sp.DEVNULL,stderr=sp.DEVNULL,env=environment or env,start_new_session=dedicated)
        processes.append(p)
        return p
    try:
        private(desktop,True)
        (desktop/'user-dirs.dirs').write_text('XDG_DOWNLOAD_DIR="$HOME/.distantgaze-browser/downloads"\n')
        # Chromium's XDG portal registration may migrate its process to an
        # uncapped systemd scope. It must not reach the user's or host's bus.
        # Upstream: components/dbus/xdg/systemd.cc, portal.cc and
        # ui/shell_dialogs/select_file_dialog_linux_portal.cc (in-process dialog).
        session_bus=desktop/'no-session-bus'
        system_bus=desktop/'no-system-bus'
        if os.path.lexists(session_bus) or os.path.lexists(system_bus):
            fail('UNSAFE')
        browser_env=dict(env,XDG_RUNTIME_DIR=str(desktop),XDG_CONFIG_HOME=str(desktop),
                         DBUS_SESSION_BUS_ADDRESS='unix:path='+str(session_bus),
                         DBUS_SYSTEM_BUS_ADDRESS='unix:path='+str(system_bus),
                         NO_CHROME_XDG_PORTAL_FILE_DIALOG='1',GTK_USE_PORTAL='0')
        command('/usr/bin/xauth','-f',str(auth),input=('add '+display+' . '+secrets.token_hex(16)+'\n').encode(),check=True)
        listener=socket.socket(socket.AF_UNIX)
        listener.bind(str(clip))
        os.chmod(clip,0o600)
        private_file(clip,stat.S_ISSOCK)
        listener.listen(2)
        listener.setblocking(False)
        x=spawn(vnc,display,'-auth',str(auth),'-nolisten','tcp','-rfbport','-1','-rfbunixpath',str(sock),
                '-rfbunixmode','0600','-SecurityTypes','None','-geometry','1440x900','-depth','24','-AlwaysShared','-AcceptSetDesktopSize=0','-SendCutText=0','-AcceptCutText=0')
        for _ in range(80):
            if x.poll()!=None:
                fail('DISPLAY_MISSING')
            if sock.is_socket() and command('/usr/bin/xprintidle').returncode==0:
                break
            time.sleep(.1)
        else:
            fail('DISPLAY_MISSING')
        private_file(sock,stat.S_ISSOCK)
        private_file(auth)
        if not process_member(x.pid,group,vnc) or not no_listener(x.pid):
            fail('UNSAFE')
        default=private(data/'Default',True)
        prefs=default/'Preferences'
        # Reset the default for every launch, preserving ordinary profile
        # settings. Never follow a replaced Preferences symlink.
        try:
            st=private_file(prefs)
            if st.st_size>16*1048576:
                fail('LIMIT')
            settings=json.loads(prefs.read_text())
        except FileNotFoundError:
            settings={}
        settings['download']=dict(settings.get('download',{}),default_directory=str(downloads),prompt_for_download=False)
        temp=default/('Preferences.dg-'+secrets.token_hex(16))
        try:
            with temp.open('x') as out:
                json.dump(settings,out)
            temp.replace(prefs)
        finally:
            temp.unlink(missing_ok=True)
        browser=spawn(chrome,'--user-data-dir='+str(data),'--ozone-platform=x11','--no-first-run','--no-default-browser-check',
                      '--disable-background-networking','--disable-sync','--start-maximized','--window-size=1440,900','about:blank',
                      environment=browser_env,dedicated=True)
        for _ in range(100):
            if browser.poll()!=None:
                fail('SANDBOX_REQUIRED')
            if not process_member(browser.pid,group,chrome):
                fail('LIMIT')
            count,unsafe=renderers(cg)
            if count and not unsafe and no_listener(browser.pid):
                break
            time.sleep(.1)
        else:
            fail('SANDBOX_REQUIRED')
        if not browser_windows({'display':display,'group':group},'1440x900',8):
            fail('DISPLAY_MISSING')
        deadline=time.monotonic()+12
        unsafe_since=None
        while browser.poll()==None and x.poll()==None and not stop.exists():
            if not process_member(browser.pid,group,chrome) or not process_member(x.pid,group,vnc):
                fail('LIMIT')
            _,unsafe=renderers(cg)
            if unsafe:
                # A freshly forked renderer can be observed just before its
                # sandbox initialization. Never accept a persistent bypass.
                if unsafe_since is None:
                    unsafe_since=time.monotonic()
                if time.monotonic()-unsafe_since>=1:
                    fail('SANDBOX_REQUIRED')
            else:
                unsafe_since=None
            if not no_listener(x.pid) or not no_listener(browser.pid):
                fail('UNSAFE')
            left=1800-idle()
            if left<=0:
                normal_close=accepted.exists()
                break
            if not accepted.exists() and time.monotonic()>deadline:
                break
            tmp=live/'state.new'
            tmp.write_text(json.dumps(dict(session=sid,profile=profile,display=display,pid=os.getpid(),group=group,
                                           browser_pid=browser.pid,x_pid=x.pid,memory=int(memory),cpus=int(cpus),remaining=left)))
            tmp.replace(live/'state')
            if accepted.exists():
                serve_clipboard(listener)
            time.sleep(1)
        if stop.exists() and accepted.exists() and browser.poll()==None and x.poll()==None:
            normal_close=True
    finally:
        if listener is not None:
            listener.close()
        for p in reversed(processes):
            if p.poll()!=None:
                continue
            # On an accepted normal stop/idle, close verified X windows
            # through the ordinary Chromium UI protocol first, giving the
            # browser time to flush cookies/storage while Xvnc stays alive.
            # Then try main-only TERM before the exact group fallback.
            if (p is browser and normal_close and process_member(p.pid,group,chrome)
                    and process_member(x.pid,group,vnc)):
                if browser_windows({'display':display,'group':group},settle=2):
                    try:
                        p.wait(timeout=6)
                        continue
                    except sp.TimeoutExpired:
                        pass
                if p.poll() is None:
                    p.terminate()
                    try:
                        p.wait(timeout=4)
                        continue
                    except sp.TimeoutExpired:
                        pass
                else:
                    continue
            # A canceled/unsafe launch, escaped main or timed-out graceful
            # close terminates only the exact launched process session.
            try:
                if p is browser and os.getpgid(p.pid)==p.pid:
                    os.killpg(p.pid,signal.SIGTERM)
                else:
                    p.terminate()
            except ProcessLookupError:
                pass
            try:
                p.wait(timeout=4)
            except sp.TimeoutExpired:
                try:
                    if p is browser and os.getpgid(p.pid)==p.pid:
                        os.killpg(p.pid,signal.SIGKILL)
                    else:
                        p.kill()
                except ProcessLookupError:
                    pass
                p.wait()
        for p in (live/'state',live/'state.new',auth,sock,clip,stop,accepted):
            p.unlink(missing_ok=True)
        if desktop.exists() and shutil.rmtree.avoids_symlink_attacks:
            private(desktop)
            shutil.rmtree(desktop)

def main():
    if not uid or uid!=os.geteuid() or str(uid)!=expected or home.resolve()!=home:
        fail('DENIED')
    private(base,True)
    global profiles,downloads,sock,clip,stop,accepted
    profiles=private(base/'profiles',True)
    downloads=private(base/'downloads',True)
    if not runtime.is_dir():
        fail('RUNTIME_MISSING')
    private(runtime)
    private(live,True)
    sock=live/(sid+'.rfb')
    clip=live/(sid+'.clip')
    stop=live/(sid+'.stop')
    accepted=live/(sid+'.accepted')
    if action=='worker':
        try:
            worker()
        except BaseException as e:
            # The launcher polls this bounded private failure marker. If its
            # SSH channel is already gone, remove it rather than leave state.
            error=live/(sid+'.error')
            try:
                with error.open('x') as out:
                    out.write(getattr(e,'reason','SANDBOX_REQUIRED'))
                until=time.monotonic()+8
                while error.exists() and time.monotonic()<until:
                    time.sleep(.1)
            finally:
                error.unlink(missing_ok=True)
            raise
        return
    if action=='status':
        listing()
        return
    with locked() as lock:
        v=state()
        p=profiles/profile
        if action=='create':
            if len(list(profiles.iterdir()))>=32 or p.exists():
                fail('CONFLICT')
            p.mkdir()
        elif action in ('plan','delete'):
            if v.get('profile')==profile:
                fail('CONFLICT')
            rev=stamp(p)
            if action=='plan':
                emit(revision=rev)
                return
            if rev!=version or not shutil.rmtree.avoids_symlink_attacks:
                fail('CONFLICT')
            trash=base/('purge-'+secrets.token_hex(16))
            p.rename(trash)
            shutil.rmtree(trash)
        elif action=='start':
            if v:
                fail('CONFLICT')
            private(p)
            if dependency():
                fail(dependency())
            args=['/usr/bin/systemd-run','--user','--quiet','--collect','--unit='+unit,'--service-type=exec',
                  '-p','KillMode=control-group','-p','MemoryMax='+memory+'M','-p','CPUQuota='+str(int(cpus)*100)+'%',
                  '-p','TimeoutStopSec=10s','-p','StandardOutput=null','-p','StandardError=null',
                  python,'-I','-c',bootstrap,'worker',expected,profile,sid,memory,cpus,'-']
            if command(*args).returncode:
                fail('RUNTIME_MISSING')
            error=live/(sid+'.error')
            for _ in range(340):
                if error.exists():
                    if private_file(error).st_size>100:
                        fail('UNSAFE')
                    reason=error.read_text()
                    error.unlink()
                    fail(reason)
                current=state()
                if current.get('session')==sid:
                    if not owned(current):
                        stop.touch()
                        fail('LIMIT')
                    emit(ready=True)
                    if sys.stdin.buffer.readline(8)!=b'accept\n':
                        stop.touch()
                        return
                    if not owned(state()):
                        stop.touch()
                        fail('LIMIT')
                    accepted.touch()
                    break
                time.sleep(.1)
            else:
                stop.touch()
                fail('LIMIT')
        elif v.get('session')!=sid or v.get('profile')!=profile or not authorized(v):
            fail('DENIED')
        elif action in ('clipboard','clipboard-write'):
            if action=='clipboard':
                clipboard_proxy(b'R')
                return
            emit(ready=True)
            data=sys.stdin.buffer.read(16385)
            if not data or len(data)>16384 or b'\0' in data:
                fail('LIMIT')
            clipboard_proxy(b'W'+data)
            return
        elif action=='resize':
            env.update(DISPLAY=v['display'],XAUTHORITY=str(live/(sid+'.auth')))
            config=command('/usr/bin/xrandr','--current')
            previous=re.search(rb'current (\d+) x (\d+)',config.stdout)
            previous='x'.join(g.decode('ascii') for g in previous.groups()) if previous else ''
            if command('/usr/bin/xrandr','-s',version).returncode:
                fail('DISPLAY_MISSING')
            if not browser_windows(v,version):
                if previous in ('1024x768','1280x720','1440x900','1920x1080') and previous!=version:
                    if not command('/usr/bin/xrandr','-s',previous).returncode:
                        browser_windows(v,previous)
                fail('DISPLAY_MISSING')
        elif action=='stop':
            stop.touch()
            group=Path('/sys/fs/cgroup')/v['group'].strip().split('::')[-1].lstrip('/')
            for _ in range(300):
                try:
                    occupied=bool((group/'cgroup.procs').read_text().strip())
                except FileNotFoundError:
                    occupied=False
                if not occupied and not state() and not any(os.path.lexists(p) for p in
                        (sock,clip,accepted,stop,live/(sid+'.auth'),live/(sid+'.desktop'))):
                    break
                time.sleep(.1)
            else:
                fail('CONFLICT')
        elif action=='attach':
            s=socket.socket(socket.AF_UNIX)
            s.connect(str(sock))
            fcntl.flock(lock,fcntl.LOCK_UN)
            import threading
            def incoming():
                try:
                    while data:=os.read(0,65536):
                        s.sendall(data)
                finally:
                    s.shutdown(socket.SHUT_RDWR)
            threading.Thread(target=incoming,daemon=True).start()
            while data:=s.recv(65536):
                sys.stdout.buffer.write(data)
                sys.stdout.buffer.flush()
            return
        else:
            fail('DENIED')
        listing()

main()
