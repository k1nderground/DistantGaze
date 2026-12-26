# Embedded SSH helper. No installed agent, listener or shell command input.
import os, sys, pwd, stat, json, re, fcntl, shutil, socket, secrets, time, subprocess as sp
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

def dependency():
    for path,code in [(chrome,'CHROME_MISSING'),(vnc,'DISPLAY_MISSING'),('/usr/bin/xauth','DISPLAY_MISSING'),('/usr/bin/xrandr','DISPLAY_MISSING'),('/usr/bin/xprintidle','DISPLAY_MISSING'),('/usr/bin/systemd-run','RUNTIME_MISSING')]:
        if not os.access(path,os.X_OK):
            return code
        s=os.stat(path)
        if s.st_uid or s.st_mode&0o022:
            return 'UNSAFE'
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

def authorized(v):
    if not v:
        return False
    try:
        private_file(live/(v['session']+'.accepted'))
        private_file(live/(v['session']+'.rfb'),stat.S_ISSOCK)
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

def xclip():
    p='/usr/bin/xclip'
    if not os.access(p,os.X_OK):
        fail('CLIPBOARD_MISSING')
    st=os.stat(p)
    if st.st_uid or st.st_mode&0o022:
        fail('UNSAFE')
    return [p,'-selection','clipboard','-t','UTF8_STRING']

def clipboard_read():
    import signal
    timed_out=False
    with sp.Popen(xclip()+['-o'],env=env,stdout=sp.PIPE,stderr=sp.DEVNULL) as reader:
        def deadline(*_):
            nonlocal timed_out
            timed_out=True
            reader.kill()
        signal.signal(signal.SIGALRM,deadline)
        signal.alarm(4)
        try:
            data=reader.stdout.read(16385)
        finally:
            signal.alarm(0)
            reader.kill()
    if timed_out:
        fail('CLIPBOARD_FAILED')
    if len(data)>16384:
        fail('LIMIT')
    return data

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
    env.update(DISPLAY=display,XAUTHORITY=str(auth),XDG_CONFIG_HOME=str(live),XDG_CACHE_HOME=str(data/'cache'))
    (live/'user-dirs.dirs').write_text('XDG_DOWNLOAD_DIR="$HOME/.distantgaze-browser/downloads"\n')
    command('/usr/bin/xauth','-f',str(auth),input=('add '+display+' . '+secrets.token_hex(16)+'\n').encode(),check=True)
    processes=[]
    def spawn(*args):
        p=sp.Popen(args,stdin=sp.DEVNULL,stdout=sp.DEVNULL,stderr=sp.DEVNULL,env=env)
        processes.append(p)
        return p
    try:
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
        if not no_listener(x.pid):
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
                      '--disable-background-networking','--disable-sync','--start-maximized','--window-size=1440,900','about:blank')
        for _ in range(100):
            if browser.poll()!=None:
                fail('SANDBOX_REQUIRED')
            count,unsafe=renderers(cg)
            if count and not unsafe and no_listener(browser.pid):
                break
            time.sleep(.1)
        else:
            fail('SANDBOX_REQUIRED')
        deadline=time.monotonic()+12
        unsafe_since=None
        while browser.poll()==None and x.poll()==None and not stop.exists():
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
            if left<=0 or (not accepted.exists() and time.monotonic()>deadline):
                break
            tmp=live/'state.new'
            tmp.write_text(json.dumps(dict(session=sid,profile=profile,display=display,pid=os.getpid(),group=group,
                                           memory=int(memory),cpus=int(cpus),remaining=left)))
            tmp.replace(live/'state')
            time.sleep(1)
    finally:
        for p in reversed(processes):
            if p.poll()==None:
                p.terminate()
                try:
                    p.wait(timeout=4)
                except sp.TimeoutExpired:
                    p.kill()
                    p.wait()
        (live/'state').unlink(missing_ok=True)
        for p in (auth,sock,stop,accepted):
            p.unlink(missing_ok=True)

def main():
    if not uid or uid!=os.geteuid() or str(uid)!=expected or home.resolve()!=home:
        fail('DENIED')
    private(base,True)
    global profiles,downloads,sock,stop,accepted
    profiles=private(base/'profiles',True)
    downloads=private(base/'downloads',True)
    if not runtime.is_dir():
        fail('RUNTIME_MISSING')
    private(runtime)
    private(live,True)
    sock=live/(sid+'.rfb')
    stop=live/(sid+'.stop')
    accepted=live/(sid+'.accepted')
    if action=='worker':
        try:
            worker()
        except BaseException as e:
            (live/(sid+'.error')).write_text(getattr(e,'reason','SANDBOX_REQUIRED'))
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
            for _ in range(250):
                if error.exists():
                    reason=error.read_text()
                    error.unlink()
                    fail(reason)
                if state().get('session')==sid:
                    emit(ready=True)
                    if sys.stdin.buffer.readline(8)!=b'accept\n':
                        stop.touch()
                        return
                    accepted.touch()
                    break
                time.sleep(.1)
            else:
                stop.touch()
                fail('LIMIT')
        elif v.get('session')!=sid or v.get('profile')!=profile or not authorized(v):
            fail('DENIED')
        elif action in ('clipboard','clipboard-write'):
            env.update(DISPLAY=v['display'],XAUTHORITY=str(live/(sid+'.auth')))
            if action=='clipboard':
                emit(text=clipboard_read().decode('utf8','replace'))
                return
            writer=xclip()
            emit(ready=True)
            data=sys.stdin.buffer.read(16385)
            if not data or len(data)>16384 or b'\0' in data:
                fail('LIMIT')
            try:
                data.decode('utf8','strict')
                # xclip forks as the X selection owner. It releases on a
                # subsequent owner change or termination of this private X
                # display; data stays in memory and travels only on stdin.
                r=sp.run(writer+['-i','-silent'],input=data,stdout=sp.DEVNULL,stderr=sp.DEVNULL,
                         env=env,timeout=4,start_new_session=True)
                if r.returncode or clipboard_read()!=data:
                    fail('CLIPBOARD_FAILED')
            except (UnicodeDecodeError,sp.TimeoutExpired):
                fail('CLIPBOARD_FAILED')
            emit(written=True)
            return
        elif action=='resize':
            env.update(DISPLAY=v['display'],XAUTHORITY=str(live/(sid+'.auth')))
            if command('/usr/bin/xrandr','-s',version).returncode:
                fail('DISPLAY_MISSING')
        elif action=='stop':
            stop.touch()
            for _ in range(120):
                if not sock.exists() and not state():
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
