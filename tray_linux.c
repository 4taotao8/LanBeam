// GTK and AppIndicator are optional, matching the desktop WebKit fallback.
#include <stdint.h>
#include <dlfcn.h>
#include <stddef.h>

extern void lanbeamTrayState(uintptr_t handle, int connected);
extern void lanbeamWindowReady(uintptr_t handle);

typedef struct {
    int type;
    void *window;
    int8_t send_event;
    unsigned changed_mask, new_window_state;
} WindowStateEvent;
enum { ICONIFIED = 1 << 1 };

static void *window, *indicator;
static uintptr_t owner;
static int connected, hidden, waiting;
static void (*show_all)(void *);
static void (*hide_widget)(void *);
static void (*present)(void *);
static void (*deiconify)(void *);
static void (*destroy_widget)(void *);
static void (*set_status)(void *, int);
static int (*idle)(int (*)(void *), void *);

static void restore(void *item, void *data) {
    if (!window) return;
    waiting = hidden = 0;
    deiconify(window);
    show_all(window);
    present(window);
}
static void minimize(void) {
    if (window && connected && !hidden) {
        hidden = 1;
        hide_widget(window);
    }
}
static int state_changed(void *widget, WindowStateEvent *state, void *data) {
    if ((state->changed_mask & ICONIFIED) && (state->new_window_state & ICONIFIED))
        minimize();
    return 0;
}
static void quit(void *item, void *data) {
    if (window) destroy_widget(window);
}

static int window_command(void *show) {
    if (show) restore(NULL, NULL);
    else minimize();
    return 0;
}
void tray_request(int show) {
    if (idle) idle(window_command, (void *)(uintptr_t)show);
}

static void host_changed(void *sender, int ready, void *data) {
    if (!window || !owner) return;
    connected = ready;
    lanbeamTrayState(owner, ready);
    if (ready && waiting) {
        waiting = 0;
        hidden = 1;
    } else if (!ready && hidden) {
        // Don't strand the window if GNOME's tray extension is turned off.
        restore(NULL, NULL);
    }
}

static int startup_timeout(void *data) {
    if (window && waiting) restore(NULL, NULL);
    return 0;
}

static int setup_indicator(const char *dir) {
    void *lib = dlopen("libayatana-appindicator3.so.1", RTLD_NOW | RTLD_LOCAL);
    if (!lib) lib = dlopen("libappindicator3.so.1", RTLD_NOW | RTLD_LOCAL);
    if (!lib) return 0;
    #define GET(type, name, args) type (*name) args = dlsym(lib,#name); if (!name) return 0
    GET(void *, app_indicator_new_with_path, (const char*,const char*,int,const char*));
    GET(void, app_indicator_set_menu, (void*,void*));
    GET(void, app_indicator_set_title, (void*,const char*));
    GET(void *, gtk_menu_new, (void));
    GET(void *, gtk_menu_item_new_with_label, (const char*));
    GET(void, gtk_menu_shell_append, (void*,void*));
    GET(unsigned long,g_signal_connect_data,(void*,const char*,void*,void*,void*,int));
    set_status = dlsym(lib,"app_indicator_set_status");
    if (!set_status) return 0;
    indicator = app_indicator_new_with_path("lanbeam",dir ? "lanbeam-tray" : "folder-remote",0,dir);
    if (!indicator) return 0;
    void *menu = gtk_menu_new();
    void *open = gtk_menu_item_new_with_label("显示轻传");
    void *exit = gtk_menu_item_new_with_label("退出轻传");
    gtk_menu_shell_append(menu,open);
    gtk_menu_shell_append(menu,exit);
    g_signal_connect_data(open,"activate",restore,NULL,NULL,0);
    g_signal_connect_data(exit,"activate",quit,NULL,NULL,0);
    g_signal_connect_data(window,"window-state-event",state_changed,NULL,NULL,0);
    g_signal_connect_data(indicator,"connection-changed",host_changed,NULL,NULL,0);
    show_all(menu);
    app_indicator_set_title(indicator,"轻传 · LanBeam");
    app_indicator_set_menu(indicator,menu);
    set_status(indicator,1);
    return 1;
}

// An indicator is usable only after a tray host acknowledges it. When a
// desktop session is still starting, give its panel time to come online.
int tray_init(void *gtk, void *win, uintptr_t handle, const char *dir, int background) {
    show_all = dlsym(gtk,"gtk_widget_show_all");
    hide_widget = dlsym(gtk,"gtk_widget_hide");
    present = dlsym(gtk,"gtk_window_present");
    deiconify = dlsym(gtk,"gtk_window_deiconify");
    destroy_widget = dlsym(gtk,"gtk_widget_destroy");
    idle = dlsym(gtk,"g_idle_add");
    unsigned (*timeout)(unsigned, int(*)(void*),void*) = dlsym(gtk,"g_timeout_add");
    if (!show_all || !hide_widget || !present || !deiconify || !destroy_widget || !idle) return 0;
    window = win;
    owner = handle;
    lanbeamWindowReady(owner);
    waiting = background && timeout;
    if (!setup_indicator(dir)) waiting = 0;
    if (waiting) timeout(5000,startup_timeout,NULL);
    return waiting || hidden;
}

void tray_cleanup(void) {
    window = NULL;
    owner = 0;
    if (indicator) set_status(indicator,0);
}
