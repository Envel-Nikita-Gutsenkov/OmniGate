#include <X11/Xlib.h>
#include <X11/keysym.h>
#include <stdlib.h>
#include <stdio.h>
#include <string.h>
#include <unistd.h>

static void keyev(Display*d, Window w, int type, unsigned kc, unsigned state){
  XEvent ev; memset(&ev,0,sizeof ev);
  ev.xkey.type=type; ev.xkey.display=d; ev.xkey.window=w; ev.xkey.root=DefaultRootWindow(d);
  ev.xkey.subwindow=None; ev.xkey.time=CurrentTime; ev.xkey.x=10; ev.xkey.y=10; ev.xkey.x_root=10; ev.xkey.y_root=10;
  ev.xkey.same_screen=True; ev.xkey.keycode=kc; ev.xkey.state=state;
  XSendEvent(d,w,True,type==KeyPress?KeyPressMask:KeyReleaseMask,&ev);
}
static void key(Display*d, Window w, unsigned kc, unsigned state){
  keyev(d,w,KeyPress,kc,state); XFlush(d); usleep(20000);
  keyev(d,w,KeyRelease,kc,state); XFlush(d); usleep(20000);
}
static void clickev(Display*d, Window w, int type, int x, int y, unsigned state){
  XEvent ev; memset(&ev,0,sizeof ev);
  ev.xbutton.type=type; ev.xbutton.display=d; ev.xbutton.window=w; ev.xbutton.root=DefaultRootWindow(d);
  ev.xbutton.subwindow=None; ev.xbutton.time=CurrentTime; ev.xbutton.x=x; ev.xbutton.y=y; ev.xbutton.x_root=x; ev.xbutton.y_root=y;
  ev.xbutton.state=state; ev.xbutton.button=Button1; ev.xbutton.same_screen=True;
  XSendEvent(d,w,True,type==ButtonPress?ButtonPressMask:ButtonReleaseMask,&ev);
}
int main(int argc,char**argv){
  if(argc<3){fprintf(stderr,"usage: xsend2 WIN click X Y | key KEYSYM [state] | ctrlv\n");return 2;}
  Display*d=XOpenDisplay(NULL); if(!d){fprintf(stderr,"no display\n");return 1;}
  Window w=strtoul(argv[1],0,0);
  if(!strcmp(argv[2],"click")){
    int x=atoi(argv[3]), y=atoi(argv[4]);
    clickev(d,w,ButtonPress,x,y,0); XFlush(d); usleep(30000);
    clickev(d,w,ButtonRelease,x,y,0); XFlush(d);
  } else if(!strcmp(argv[2],"key") || !strcmp(argv[2],"key1")){
    KeySym ks=XStringToKeysym(argv[3]); unsigned kc=XKeysymToKeycode(d,ks);
    unsigned st=(argc>4)?(unsigned)strtoul(argv[4],0,0):0;
    if(ks==NoSymbol){fprintf(stderr,"bad keysym\n");return 2;}
    if(!strcmp(argv[2],"key")) { key(d,w,kc,st); }
    else { keyev(d,w,KeyPress,kc,st); XFlush(d); }
  } else if(!strcmp(argv[2],"ctrlv")){
    unsigned kc=XKeysymToKeycode(d,XK_v);
    key(d,w,kc,ControlMask);
  } else if(!strcmp(argv[2],"ctrlv2")){
    unsigned ctrl=XKeysymToKeycode(d,XK_Control_L), kc=XKeysymToKeycode(d,XK_v);
    keyev(d,w,KeyPress,ctrl,0); XFlush(d); usleep(20000);
    keyev(d,w,KeyPress,kc,ControlMask); XFlush(d); usleep(20000);
    keyev(d,w,KeyRelease,kc,ControlMask); XFlush(d); usleep(20000);
    keyev(d,w,KeyRelease,ctrl,0); XFlush(d);
  } else { fprintf(stderr,"bad cmd\n"); return 2; }
  return 0;
}
