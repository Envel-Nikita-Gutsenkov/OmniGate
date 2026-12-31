#include <X11/Xlib.h>
#include <X11/Xatom.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

static unsigned char *buf; static size_t buflen; static Atom target_atom, utf8_atom, text_atom, atom_atom, targets_atom, timestamp_atom, textplain_atom;

static void handle(Display *d, Window w, XSelectionRequestEvent *req) {
  XEvent ev; memset(&ev, 0, sizeof ev);
  ev.xselection.type = SelectionNotify;
  ev.xselection.display = req->display;
  ev.xselection.requestor = req->requestor;
  ev.xselection.selection = req->selection;
  ev.xselection.target = req->target;
  ev.xselection.time = req->time;
  ev.xselection.property = None;
  Atom prop = req->property != None ? req->property : req->target;
  if (req->target == targets_atom) {
    Atom list[6]; int n = 0;
    list[n++] = targets_atom; list[n++] = timestamp_atom; list[n++] = target_atom;
    if (target_atom == utf8_atom) { list[n++] = text_atom; list[n++] = XA_STRING; list[n++] = textplain_atom; }
    XChangeProperty(d, req->requestor, prop, XA_ATOM, 32, PropModeReplace, (unsigned char*)list, n);
    ev.xselection.property = prop;
  } else if (req->target == target_atom || (target_atom == utf8_atom && (req->target == text_atom || req->target == XA_STRING || req->target == textplain_atom))) {
    Atom type = (target_atom == utf8_atom) ? (req->target == XA_STRING ? XA_STRING : (req->target == textplain_atom ? textplain_atom : utf8_atom)) : target_atom;
    XChangeProperty(d, req->requestor, prop, type, 8, PropModeReplace, buf, (int)buflen);
    ev.xselection.property = prop;
  } else if (req->target == timestamp_atom) {
    long t = CurrentTime;
    XChangeProperty(d, req->requestor, prop, XA_INTEGER, 32, PropModeReplace, (unsigned char*)&t, 1);
    ev.xselection.property = prop;
  }
  XSendEvent(d, req->requestor, False, 0, &ev);
  XFlush(d);
}

int main(int argc, char **argv) {
  if (argc < 2) { fprintf(stderr, "usage: xclipset <target|text> [file]\n"); return 2; }
  const char *mode = argv[1];
  FILE *f = argc > 2 ? fopen(argv[2], "rb") : stdin;
  if (!f) { perror("open"); return 1; }
  size_t cap = 4096; buflen = 0; buf = malloc(cap);
  for (;;) { if (buflen == cap) { cap *= 2; buf = realloc(buf, cap); } size_t r = fread(buf + buflen, 1, cap - buflen, f); if (!r) break; buflen += r; }
  if (f != stdin) fclose(f);
  if (fork() != 0) { usleep(150000); return 0; }
  setsid();
  Display *d = XOpenDisplay(NULL); if (!d) { fprintf(stderr, "no display\n"); return 1; }
  Window w = XCreateSimpleWindow(d, DefaultRootWindow(d), 0, 0, 1, 1, 0, 0, 0);
  utf8_atom = XInternAtom(d, "UTF8_STRING", False); text_atom = XInternAtom(d, "TEXT", False);
  atom_atom = XInternAtom(d, "ATOM", False); targets_atom = XInternAtom(d, "TARGETS", False);
  timestamp_atom = XInternAtom(d, "TIMESTAMP", False); textplain_atom = XInternAtom(d, "text/plain;charset=utf-8", False);
  if (strcmp(mode, "text") == 0) target_atom = utf8_atom; else target_atom = XInternAtom(d, mode, False);
  Atom clip = XInternAtom(d, "CLIPBOARD", False);
  XSetSelectionOwner(d, clip, w, CurrentTime);
  if (XGetSelectionOwner(d, clip) != w) { fprintf(stderr, "cannot own clipboard\n"); return 1; }
  XFlush(d);
  for (;;) {
    XEvent ev; XNextEvent(d, &ev);
    if (ev.type == SelectionRequest) handle(d, w, &ev.xselectionrequest);
    else if (ev.type == SelectionClear) break;
  }
  return 0;
}
