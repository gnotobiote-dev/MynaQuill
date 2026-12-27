# mynaquill.ico と版の情報から、go build が自動で取り込む rsrc_windows_amd64.syso (COFF) を作る
import struct,os,re
H=os.path.dirname(os.path.abspath(__file__))+'/';ver=re.search(r'version = "([\d.]+)"',open(H+'../main.go',encoding='utf-8').read()).group(1)
b=open(H+'mynaquill.ico','rb').read();n=struct.unpack_from('<H',b,4)[0];icons=[];grp=struct.pack('<HHH',0,1,n)
for i in range(n):
    e=struct.unpack_from('<BBBBHHII',b,6+16*i);icons.append(b[e[7]:e[7]+e[6]]);grp+=struct.pack('<BBBBHHIH',*e[:7],i+1)
pad=lambda x,a=4:x+b'\0'*(-len(x)%a)
def node(key,val=b'',vlen=0,typ=1,kids=()):
    h=pad(b'\0'*6+(key+'\0').encode('utf-16le'))+val
    for k in kids:h=pad(h)+k
    return struct.pack('<HHH',len(h),vlen,typ)+h[6:]
S=lambda k,v:node(k,(v+'\0').encode('utf-16le'),len(v)+1)
v=[int(x) for x in ver.split('.')]+[0];ms,ls=v[0]<<16|v[1],v[2]<<16|v[3]
fixed=struct.pack('<13I',0xFEEF04BD,0x10000,ms,ls,ms,ls,0x3F,0,0x40004,1,0,0,0)
info=node('VS_VERSION_INFO',fixed,52,0,[node('StringFileInfo',kids=[node('041104B0',kids=[S('FileDescription','MynaQuill'),S('FileVersion',ver),S('ProductName','MynaQuill'),S('ProductVersion',ver),S('OriginalFilename','MynaQuill.exe')])]),node('VarFileInfo',kids=[node('Translation',struct.pack('<HH',0x0411,0x04B0),4,0)])])
T=[(3,[(i+1,d) for i,d in enumerate(icons)]),(14,[(1,grp)]),(16,[(1,info)])] # アイコン本体・一覧・版情報
hdr=lambda c:struct.pack('<IIHHHH',0,0,0,0,0,c)
leaves=[d for _,r in T for _,d in r];oT=16+8*len(T);oN=oT+sum(16+8*len(r) for _,r in T);oL=oN+24*len(leaves);oD=(oL+16*len(leaves)+7)&~7
root=hdr(len(T));lv2=lv3=ent=data=b'';rel=[];k=0;p2=oT
for t,r in T:
    root+=struct.pack('<II',t,0x80000000|p2);p2+=16+8*len(r);lv2+=hdr(len(r))
    for i,d in r:
        lv2+=struct.pack('<II',i,0x80000000|(oN+24*k));lv3+=hdr(1)+struct.pack('<II',0x411,oL+16*k)
        rel.append(oL+16*k);ent+=struct.pack('<IIII',oD+len(data),len(d),0,0);data+=pad(d,8);k+=1
sec=pad(root+lv2+lv3+ent,8);assert len(sec)==oD;sec+=data
raw=20+40;rp=raw+len(sec);sym=rp+10*len(rel)
o=struct.pack('<HHIIIHH',0x8664,1,0,sym,1,0,0)+struct.pack('<8sIIIIIIHHI',b'.rsrc',0,0,len(sec),raw,rp,0,len(rel),0,0x40000040)+sec
o+=b''.join(struct.pack('<IIH',a,0,3) for a in rel)+struct.pack('<8sIhHBB',b'.rsrc',0,1,0,3,0)+struct.pack('<I',4)
open(H+'../rsrc_windows_amd64.syso','wb').write(o);print('syso',ver,len(o))
