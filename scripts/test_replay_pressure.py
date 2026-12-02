# Local synthetic Agenux backpressure regression; no credentials or real devices.
import subprocess,tempfile,socket,json,select,time,base64,os,shutil
source=os.environ.get('JANUS_AGENUX_SOURCE')
if not source:raise SystemExit('Set JANUS_AGENUX_SOURCE to the local Agenux source directory')
root=tempfile.mkdtemp(prefix='jp-',dir='/private/tmp');proc=subprocess.Popen(['bun',os.path.join(source,'tests','managed-fixture.mjs'),root],stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,text=True)
s=None;passed=False
try:
 for i in range(2):json.loads(proc.stdout.readline())
 s=socket.socket(socket.AF_UNIX);s.connect(root+'/owner.sock');f=s.makefile('rb');sid='00000000-0000-4000-8000-000000000002'
 def send(i,m,p):s.sendall((json.dumps({'jsonrpc':'2.0','id':i,'method':m,'params':p})+'\n').encode())
 def reply(i):
  while True:
   line=f.readline()
   if not line:raise RuntimeError('early EOF')
   obj=json.loads(line)
   if obj.get('id')==i:return obj.get('result',{})
 send(1,'initialize',{'version':1,'tools':[]});reply(1)
 send(2,'session.resume',{'sessionId':sid});reply(2)
 send(3,'terminal.open',{'sessionId':sid,'cols':80,'rows':24,'mode':'control'});a=reply(3)
 for i in range(60):
  send(100+i,'terminal.input',{'sessionId':sid,'attachmentId':a['attachmentId'],'epoch':a['epoch'],'data':base64.b64encode(('x'*3000+'\n').encode()).decode()});reply(100+i)
 time.sleep(.3)
 for i in range(20):send(200+i,'terminal.read',{'sessionId':sid,'attachmentId':a['attachmentId'],'afterSeq':0})
 time.sleep(.5);s.settimeout(5);n=0;size=0
 while True:
  line=f.readline()
  if not line:passed=n>0;print(json.dumps({'eof':True,'validFrames':n,'bytes':size}));break
  size+=len(line)
  try:json.loads(line);n+=1
  except json.JSONDecodeError as e:print(json.dumps({'invalid':True,'lineBytes':len(line),'offset':e.pos,'newline':line.endswith(b'\n'),'validFrames':n}));break
 if passed:
  s.close();s=socket.socket(socket.AF_UNIX);s.connect(root+'/owner.sock');f=s.makefile('rb');s.settimeout(5)
  send(500,'initialize',{'version':1,'tools':[]});reply(500)
  send(501,'session.resume',{'sessionId':sid});reply(501)
  send(502,'terminal.open',{'sessionId':sid,'cols':80,'rows':24,'mode':'view'});restored=reply(502)
  passed=bool(a.get('runId')) and restored.get('runId')==a['runId']
  print(json.dumps({'resumedSameRun':passed,'role':restored.get('role')}))
  send(503,'session.stop',{'sessionId':sid});reply(503)
except Exception as e:passed=False;print(json.dumps({'exceptionType':type(e).__name__}))
finally:
 if s:s.close()
 proc.terminate();proc.wait(timeout=5);shutil.rmtree(root)

if not passed:raise SystemExit(1)
