"""Local U6 query-only probe. No SSH, credentials, mode enablement or input logs."""
import json,os,re,select,signal,sys,termios,time,tty

MODES=(9,1000,1001,1002,1003,1004,1005,1006,1007,1015,1016,2004)

def classify(data):
 private={}
 for mode,state in re.findall(rb'\x1b\[\?([0-9]+);([0-4])\$y',data):
  number=int(mode)
  if number in MODES:private[number]=int(state)
 modifier=re.findall(rb'\x1b\[>4;([0-9]+)m',data)
 kitty=re.findall(rb'\x1b\[\?([0-9]+)u',data)
 labels={0:'unrecognized',1:'set',2:'reset',3:'permanently_set',4:'permanently_reset'}
 return {'privateModes':{str(n):{'response':labels.get(private.get(n),'no_response_unknown'),'cliAllowsRemoteChange':private.get(n) in (1,2)} for n in MODES},'modifyOtherKeys':{'baseline':int(modifier[-1]) if modifier else None,'cliAllowsRemoteChange':bool(modifier)},'kitty':{'reportedFlags':int(kitty[-1]) if kitty else None,'positiveKeyboardInputTested':False},'remoteRecoveryTested':False}

def probe():
 if not os.isatty(0) or not os.isatty(1):raise RuntimeError('Run in a dedicated real local terminal, not a pipe')
 input('仅查询本机终端能力；不连接远端、不启用增强模式。按 Enter 开始，随后一秒内不要输入：')
 original=termios.tcgetattr(0);previous={}
 def stop(signum,frame):raise KeyboardInterrupt()
 for sig in (signal.SIGTERM,signal.SIGHUP):previous[sig]=signal.signal(sig,stop)
 data=bytearray()
 try:
  tty.setraw(0)
  os.write(1,(''.join('\x1b[?%d$p'%n for n in MODES)+'\x1b[?4m\x1b[?u').encode())
  deadline=time.monotonic()+1
  while time.monotonic()<deadline and len(data)<8192:
   if select.select([0],[],[],max(0,deadline-time.monotonic()))[0]:
    chunk=os.read(0,min(1024,8192-len(data)))
    if not chunk:break
    if b'\x03' in chunk:raise KeyboardInterrupt()
    data.extend(chunk)
 finally:
  termios.tcsetattr(0,termios.TCSANOW,original)
  for sig,handler in previous.items():signal.signal(sig,handler)
 result=classify(bytes(data));data.clear()
 after=termios.tcgetattr(0);result['termiosDiffFields']=[i for i,(a,b) in enumerate(zip(original,after)) if a!=b]
 pendin=getattr(termios,'PENDIN',0);original[3]&=~pendin;after[3]&=~pendin
 result['restoredExceptPendin']=original==after
 print(json.dumps(result,ensure_ascii=False))
 if not result['restoredExceptPendin']:raise RuntimeError('terminal baseline mismatch')

if __name__=='__main__':probe()
