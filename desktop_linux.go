package main

/*
#cgo LDFLAGS: -ldl
#include <stdlib.h>
#include <dlfcn.h>
#include <stdint.h>

// Resolve desktop libraries at runtime so the browser fallback works even
// on installations with no GTK or WebKitGTK package.
static void (*quit_loop)(void);
static int (*idle_add)(int (*)(void*),void*);
static int quit_idle(void *data) { quit_loop(); return 0; }
static void stop_window(void) { if (idle_add && quit_loop) idle_add(quit_idle,NULL); }
// GTK file managers deliver text/uri-list even when WebKitGTK reports
// an empty DOM FileList. Take over that single target at the widget.
extern void lanbeamDrop(uintptr_t,char*,int);
typedef struct { char *target; unsigned flags,info; } DropTarget;
static const unsigned char *(*selection_bytes)(void *,int *);
static void (*stop_signal)(void*,const char*);
static void files_received(void* widget,void* context,int x,int y,void* data,unsigned info,unsigned time,void* user) {
 int length=0;
 const unsigned char *bytes=selection_bytes(data,&length);
 if(bytes && length>0) lanbeamDrop((uintptr_t)user,(char*)bytes,length);
 stop_signal(widget,"drag-data-received");
}
static int handled(void* widget,void* context,int x,int y,unsigned time,void* user) {return 1;}
extern int tray_init(void*,void*,uintptr_t,const char*,int);
extern void tray_cleanup(void);
extern void tray_request(int);
static int show_window(char *title,char *url,void *icon,size_t n,uintptr_t id,const char* icon_dir,int background) {
 void *gtk=dlopen("libgtk-3.so.0",RTLD_NOW|RTLD_GLOBAL);
 if(!gtk) return 0;
 void *wk=dlopen("libwebkit2gtk-4.1.so.0",RTLD_NOW|RTLD_GLOBAL);
 if(!wk) wk=dlopen("libwebkit2gtk-4.0.so.37",RTLD_NOW|RTLD_GLOBAL);
 if(!wk) return 0;
 #define GET(ret,fn,params) ret (*fn)params=dlsym(wk,#fn); if(!fn)return 0
 GET(int,gtk_init_check,(int*,char***));
 GET(void*,gtk_window_new,(int));
 GET(void,gtk_window_set_title,(void*,char*));
 GET(void,gtk_window_set_position,(void*,int));
 GET(void,gtk_window_set_default_size,(void*,int,int));
 GET(void,gtk_widget_set_size_request,(void*,int,int));
 GET(void,gtk_container_add,(void*,void*));
 GET(void,gtk_widget_show_all,(void*));
 GET(void,gtk_main,(void));
 GET(void,g_set_prgname,(const char*));
 GET(void,g_set_application_name,(const char*));
 GET(unsigned long,g_signal_connect_data,(void*,const char*,void*,void*,void*,int));
 GET(void*,webkit_web_view_new,(void));
 GET(void,webkit_web_view_load_uri,(void*,char*));
 GET(void*,gdk_pixbuf_loader_new,(void));
 GET(int,gdk_pixbuf_loader_write,(void*,void*,size_t,void*));
 GET(int,gdk_pixbuf_loader_close,(void*,void*));
 GET(void*,gdk_pixbuf_loader_get_pixbuf,(void*));
 GET(void,gtk_window_set_icon,(void*,void*));
 GET(void,g_object_unref,(void*));
 quit_loop=dlsym(gtk,"gtk_main_quit");
 idle_add=dlsym(gtk,"g_idle_add");
 if(!quit_loop||!idle_add) return 0;
 g_set_prgname("LanBeam");
 g_set_application_name(title);
 if(!gtk_init_check(NULL,NULL)) return 0;
 void *window=gtk_window_new(0);
 gtk_window_set_title(window,title);
 gtk_window_set_position(window,1);
 gtk_window_set_default_size(window,1080,740);
 gtk_widget_set_size_request(window,680,490);
 void *loader=gdk_pixbuf_loader_new();
 if(gdk_pixbuf_loader_write(loader,icon,n,NULL)&&gdk_pixbuf_loader_close(loader,NULL)){
  gtk_window_set_icon(window,gdk_pixbuf_loader_get_pixbuf(loader));
 }
 g_object_unref(loader);
 void *view=webkit_web_view_new();
 GET(void,gtk_drag_dest_set,(void*,int,const DropTarget*,int,int));
 GET(void,gtk_drag_dest_unset,(void*));
 selection_bytes=dlsym(gtk,"gtk_selection_data_get_data_with_length");
 stop_signal=dlsym(gtk,"g_signal_stop_emission_by_name");
 if(selection_bytes && stop_signal){
  DropTarget targets[]={{"text/uri-list",0,1}};
  gtk_drag_dest_unset(view);
  gtk_drag_dest_set(view,7,targets,1,2);
  g_signal_connect_data(view,"drag-motion",handled,NULL,NULL,0);
  g_signal_connect_data(view,"drag-drop",handled,NULL,NULL,0);
  g_signal_connect_data(view,"drag-data-received",files_received,(void*)id,NULL,0);
 }
 gtk_container_add(window,view);
 g_signal_connect_data(window,"destroy",quit_loop,NULL,NULL,0);
 webkit_web_view_load_uri(view,url);
 if (!tray_init(gtk,window,id,icon_dir,background)) gtk_widget_show_all(window);
 gtk_main();
 tray_cleanup();
 return 1;
}
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/cgo"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

func linuxWindowCommand(show bool) {
	if show {
		C.tray_request(1)
	} else {
		C.tray_request(0)
	}
}

func runWindow(url string, ctx context.Context, a *app, background bool) bool {
	handle := cgo.NewHandle(a)
	defer handle.Delete()
	t, u := C.CString(title), C.CString(url)
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(u))
	icon, _ := assets.ReadFile("web/icon.png")
	defer context.AfterFunc(ctx, func() { C.stop_window() })()
	var dir *C.char
	if cache, err := os.UserCacheDir(); err == nil {
		icons := filepath.Join(cache, "LanBeam", "icons")
		if os.MkdirAll(icons, 0700) == nil && writePrivate(filepath.Join(icons, "lanbeam-tray.png"), icon, false) == nil {
			dir = C.CString(icons)
			defer C.free(unsafe.Pointer(dir))
		}
	}
	var bg C.int
	if background {
		bg = 1
	}
	defer a.trayReady.Store(false)
	return C.show_window(t, u, unsafe.Pointer(&icon[0]), C.size_t(len(icon)), C.uintptr_t(handle), dir, bg) != 0
}
func downloadFolder() string {
	if out, err := exec.Command("xdg-user-dir", "DOWNLOAD").Output(); err == nil {
		if d := strings.TrimSpace(string(out)); filepath.IsAbs(d) {
			return d
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads")
}
func openPath(path string) error {
	cmd := exec.Command("xdg-open", path)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
func chooseFolder() (string, error) {
	cmd := exec.Command("zenity", "--file-selection", "--directory", "--title=选择接收文件夹")
	out, err := cmd.Output()
	if err != nil {
		if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 1 {
			return "", nil
		}
		return "", errors.New("无法打开文件夹选择器，请直接输入文件夹路径")
	}
	return strings.TrimSpace(string(out)), nil
}
func renameNew(src, dst string) error {
	return unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
}
func showError(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	exec.Command("zenity", "--error", "--text", msg).Run()
}

func publish(root *os.Root, from, to string) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	fd := int(dir.Fd())
	return unix.Renameat2(fd, from, fd, to, unix.RENAME_NOREPLACE)
}

func lockWindow(f *os.File) (bool, error) {
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}
