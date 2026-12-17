"""Isolated Linux containers. Test-only. Never uses a remote panel."""
import http.cookiejar, json, secrets, ssl, subprocess, sys, time, urllib.request, urllib.error, urllib.parse
def docker(*args):
    return subprocess.check_output(['docker', *args],text=True).strip()

def check(image,https=True):
    password=secrets.token_hex(18)
    init='''umask 077
mkdir -p /etc/x-ui
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 -subj /CN=localhost -addext subjectAltName=IP:127.0.0.1 -out /tmp/cert -keyout /tmp/key 2>/dev/null
while [ ! -s /tmp/pw ]; do sleep 0.1; done
./x-ui setting -username demo -password "$(cat /tmp/pw)" -webBasePath /test/ -webCert /tmp/cert -webCertKey /tmp/key >/tmp/init 2>&1
rm /tmp/pw
exec ./x-ui'''
    if not https:
        init=init.replace(' -webCert /tmp/cert -webCertKey /tmp/key','')
    cid=docker('run','--rm','-d','-p','127.0.0.1::2053','--entrypoint','sh',image,'-ec',init)
    try:
        subprocess.run(['docker','exec','-i',cid,'sh','-c','umask 077; cat >/tmp/pw'],input=password.encode(),check=True)
        url=('https://' if https else 'http://')+docker('port',cid,'2053/tcp')+'/test/'
        for _ in range(40):
            if docker('exec',cid,'sh','-c','test -s /tmp/cert && echo yes || true'): break
            time.sleep(.1)
        tls=ssl.create_default_context(cadata=docker('exec',cid,'cat','/tmp/cert'))
        client=urllib.request.build_opener(urllib.request.ProxyHandler({}),urllib.request.HTTPSHandler(context=tls),urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
        def get(path,headers={}):
            return json.load(client.open(urllib.request.Request(url+path,headers=headers),timeout=8))
        def post(path,**fields):
            headers={'X-CSRF-Token':get('csrf-token')['obj'],'Origin':url[:-6],'X-Requested-With':'XMLHttpRequest'}
            req=urllib.request.Request(url+path,urllib.parse.urlencode(fields).encode(),headers)
            result=json.load(client.open(req,timeout=20))
            assert result['success'],(path,result.get('msg'))
            return result.get('obj')
        for _ in range(60):
            try:
                get('csrf-token')
                break
            except OSError: time.sleep(.2)
        post('login',username='demo',password=password)
        def admin(action='',**fields):
            return post('panel/api/xray/studio',Action=action,**fields)
        initial=admin('server')
        assert not initial.get('Token') and not initial['Grants']
        originals={}
        for i,proto in enumerate(('http','socks')):
            label='test-'+str(i)
            originals[label]=post('panel/api/xray/relay',protocol=proto,country=('MY','TH')[i],label=label,host='127.0.0.1',port=1,username='demo',password='fake-only')
        name='香港中转01-李明'
        grant=admin('create',Name=name,Entry='edge.example.org',Scope='all_nodes')
        token=grant['Token']
        assert token and len(grant['Grants'])==1
        sub=grant['Grants'][0]
        assert sub['Scope']=='all_nodes' and sub['Enabled'] and sub['Name']==name
        server=sub['ID']
        def feed(key):
            return get('studionet/v1/nodes',{'Authorization':'Bearer '+key})
        snap=feed(token)
        assert {n['name']:n['country'] for n in snap['nodes']}=={'test-0':'MY','test-1':'TH'}
        assert snap['server_name']==snap['subscription_name']==name
        assert server and snap['server_id']==server and snap['complete'] and len(snap['nodes'])==2
        def connections(snapshot):
            return {n['node_id']:n['connection'] for n in snapshot['nodes']}
        before=connections(snap)
        assert len(before)==2
        for n in snap['nodes']:
            conn=n['connection']
            origin=originals[n['name']]
            assert conn['server']=='edge.example.org' and conn['protocol']=='vless'
            assert conn['port']==sub['Ports'][n['node_id']] and conn['port']!=origin['port']
            assert conn['uuid'] and conn['uuid']!=origin['uuid']
            assert conn['short_id'] and conn['short_id']!=origin['shortId']
        assert 'fake-only' not in json.dumps(snap)
        assert 'studionet-deny' in docker('exec',cid,'sh','-c','grep -o studionet-deny /app/bin/config.json | head -1')
        info=admin('server')
        assert not info.get('Token') and token not in json.dumps(info)
        preview=info['Nodes']
        assert {n['node_id'] for n in preview}==set(before) and all('connection' not in n for n in preview)
        assert admin('link',ID=server)['Token']==token
        renamed='香港中转01-张三'
        admin('rename',ID=server,Name=renamed)
        assert admin('link',ID=server)['Token']==token
        updated=feed(token)
        assert updated['server_id']==server and updated['server_name']==updated['subscription_name']==renamed
        assert connections(updated)==before and updated['revision']!=snap['revision']
        n=admin()['Nodes'][0]
        port=next(i['connection']['port'] for i in snap['nodes'] if i['node_id']==n['node_id'])
        for enable in (False,True):
            post('panel/api/inbounds/setEnable/'+str(n['InboundID']),enable=str(enable).lower())
            tcp=docker('exec',cid,'cat','/proc/net/tcp','/proc/net/tcp6')
            listening=any(len(a)>3 and a[1].endswith(':%04X'%port) and a[3]=='0A'
                          for a in (line.split() for line in tcp.splitlines()))
            assert listening==enable,('socket after toggle',enable,listening)
            after=next(i for i in feed(token)['nodes'] if i['node_id']==n['node_id'])
            assert after['enabled']==enable and ('connection' in after)==enable
            assert after['health']==('ready' if enable else 'disabled')
        print('PASS socket and subscription after stop/start',flush=True)
        g=admin('rotate',ID=server)
        for key in ('invalid',token):
            try: feed(key)
            except urllib.error.HTTPError as e: assert e.code==401
            else: raise AssertionError('unauthorized')
        rotated=feed(g['Token'])
        assert rotated['server_id']==server and rotated['server_name']==rotated['subscription_name']==renamed
        after_rotation=connections(rotated)
        assert set(after_rotation)==set(before)
        assert all(c['uuid']!=before[k]['uuid'] and c['short_id']!=before[k]['short_id']
                   for k,c in after_rotation.items())
        if not hasattr(check,'checked'):
            # Existing scheduler processes each new identity once, including failed checks.
            for _ in range(120):
                initial=admin()['Nodes']
                if all(n['checked_at'] and not n['Checking'] for n in initial): break
                time.sleep(1)
            assert all(n['checked_at'] and n['Failure'] for n in initial)
            first={n['node_id']:n['checked_at'] for n in initial}
            time.sleep(32)
            assert all(not n['Checking'] and n['checked_at']==first[n['node_id']] for n in admin()['Nodes'])
            print('PASS one-time initial check',flush=True)
            assert all(n['Checking'] for n in admin('all')['Nodes'])
            for _ in range(115):
                status=admin()['Nodes']
                if all(not n['Checking'] and n['checked_at']!=first[n['node_id']] for n in status): break
                time.sleep(1)
            print('closed port statuses', [bool(n['Failure']) for n in status],flush=True)
            assert all(n['health']=='ready' and n['Failure'] and n['checked_at']!=first[n['node_id']] for n in status)
            assert all('connection' in n for n in feed(g['Token'])['nodes'])
            check.checked=True
        logs=subprocess.check_output(['docker','logs',cid],stderr=subprocess.STDOUT,text=True)
        assert 'fake-only' not in logs and token not in logs and g['Token'] not in logs
        print('PASS', 'HTTPS' if https else 'HTTP', 'login, HTTP/SOCKS, guards, snapshot, rotation',flush=True)
        return server
    finally:
        docker('rm','-f',cid)
if __name__=='__main__':
    image=sys.argv[1]
    assert check(image,False)!=check(image)
    print('PASS independent subscription identities')
