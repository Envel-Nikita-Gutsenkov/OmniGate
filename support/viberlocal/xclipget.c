#include <X11/Xlib.h>
#include <X11/Xatom.h>
#include <stdio.h>
#include <time.h>
#include <string.h>
int main(){
  Display*d=XOpenDisplay(NULL); if(!d){puts("nodisp");return 1;}
  Window w=XCreateSimpleWindow(d,DefaultRootWindow(d),0,0,1,1,0,0,0);
  Atom clip=XInternAtom(d,"CLIPBOARD",False);
  Atom utf8=XInternAtom(d,"UTF8_STRING",False);
  Atom prop=XInternAtom(d,"XSEL_DATA",False);
  XConvertSelection(d,clip,utf8,prop,w,CurrentTime); XFlush(d);
  XEvent ev;
  for(int i=0;i<50;i++){
    if(XCheckTypedWindowEvent(d,w,SelectionNotify,&ev)){
      if(ev.xselection.property==None){printf("NO_PROP target=%s\n", XGetAtomName(d,ev.xselection.target)); return 2;}
      Atom type; int fmt; unsigned long n,after; unsigned char*data=0;
      XGetWindowProperty(d,w,prop,0,1000000,False,AnyPropertyType,&type,&fmt,&n,&after,&data);
      printf("type=%s fmt=%d n=%lu data=[%.*s]\n",type?XGetAtomName(d,type):"none",fmt,n,(int)n,data?data:(unsigned char*)"");
      return 0;
    }
    struct timespec ts={0,20000000}; nanosleep(&ts,0);
  }
  printf("timeout\n"); return 3;
}
