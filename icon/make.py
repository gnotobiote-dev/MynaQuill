# アイコンを描く。大きい版は 書類＋カード＋署名、小さい版(32以下)は要素を減らして太くする
from playwright.sync_api import sync_playwright
import struct,os
H=os.path.dirname(os.path.abspath(__file__))+'/'
big='''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256">
<rect x="8" y="8" width="240" height="240" rx="52" fill="#1f4e8c"/>
<path d="M66 36h84l40 40v128a12 12 0 0 1-12 12H66a12 12 0 0 1-12-12V48a12 12 0 0 1 12-12z" fill="#fff"/><path d="M150 36l40 40h-30a10 10 0 0 1-10-10z" fill="#b9cbe3"/>
<g stroke="#b9cbe3" stroke-width="10" stroke-linecap="round"><path d="M78 74h48"/></g>
<g transform="translate(6 72) scale(.66)"><path d="M118 150C108 96 164 40 262 30C258 58 246 80 230 96L208 98L216 110C192 132 160 146 130 150z" fill="#1c2230"/><path d="M98 178L124 154" stroke="#1c2230" stroke-width="13" stroke-linecap="round"/><path d="M126 152L206 78" stroke="#fff" stroke-width="8" stroke-linecap="round"/></g>
<g><rect x="126" y="156" width="104" height="68" rx="11" fill="#f2a93b" stroke="#1f4e8c" stroke-width="8"/><rect x="142" y="174" width="26" height="21" rx="4" fill="#fff4dc"/><path d="M180 180h34M180 194h24" stroke="#fff4dc" stroke-width="7" stroke-linecap="round"/></g></svg>'''
small='''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32">
<rect width="32" height="32" rx="6" fill="#1f4e8c"/><path d="M7 4h12l6 6v17H7z" fill="#fff"/><path d="M19 4l6 6h-6z" fill="#b9cbe3"/>
<path d="M11 19C10 13.500 14 9.500 21.500 9C20.500 14.500 17 18.500 11 19z" fill="#1c2230"/><path d="M9.500 21L12 18" stroke="#1c2230" stroke-width="1.800" stroke-linecap="round"/>
<rect x="14" y="19" width="16" height="11" rx="2" fill="#f2a93b" stroke="#1f4e8c" stroke-width="1.6"/><rect x="17" y="22.5" width="4" height="4" fill="#fff"/></svg>'''
P=[]
with sync_playwright() as p:
    b=p.chromium.launch(executable_path='/usr/bin/google-chrome')
    for n in(16,20,24,32,40,48,64,128,256):
        g=b.new_page(viewport={'width':n,'height':n});g.set_content(f'<style>body{{margin:0}}svg{{display:block;width:{n}px;height:{n}px}}</style>'+(small if n<=32 else big));P.append((n,g.screenshot(omit_background=True)));g.close()
    b.close()
o=6+16*len(P);h=struct.pack('<HHH',0,1,len(P));d=b''
for n,q in P:h+=struct.pack('<BBBBHHII',n%256,n%256,0,0,1,32,len(q),o+len(d));d+=q
open(H+'mynaquill.ico','wb').write(h+d);open(H+'mynaquill.svg','w').write(big)
