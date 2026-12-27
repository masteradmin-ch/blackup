"""Replacement org.freedesktop.Notifications server: records every desktop
notification as one JSON line so the suite can count them (spec §4)."""
import datetime
import json
import os
import sys

OUT = os.path.expanduser("~/.desk/notifications.jsonl")

XML = """<node><interface name="org.freedesktop.Notifications">
<method name="Notify"><arg type="s" direction="in"/><arg type="u" direction="in"/>
<arg type="s" direction="in"/><arg type="s" direction="in"/><arg type="s" direction="in"/>
<arg type="as" direction="in"/><arg type="a{sv}" direction="in"/><arg type="i" direction="in"/>
<arg type="u" direction="out"/></method>
<method name="GetCapabilities"><arg type="as" direction="out"/></method>
<method name="GetServerInformation"><arg type="s" direction="out"/><arg type="s" direction="out"/>
<arg type="s" direction="out"/><arg type="s" direction="out"/></method>
<method name="CloseNotification"><arg type="u" direction="in"/></method>
<signal name="NotificationClosed"><arg type="u"/><arg type="u"/></signal>
<signal name="ActionInvoked"><arg type="u"/><arg type="s"/></signal>
</interface></node>"""


def record(app, summary, body, hints, now=None):
    now = now or datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    u = hints.get("urgency")
    return json.dumps({"at": now, "app": app, "summary": summary, "body": body,
                       "urgency": int(u) if u is not None else None}, ensure_ascii=False)


def main():
    from gi.repository import Gio, GLib
    os.makedirs(os.path.dirname(OUT), exist_ok=True)
    counter = [0]

    def on_call(conn, sender, path, iface, method, params, inv):
        if method == "Notify":
            app, _rid, _icon, summary, body, _actions, hints, _t = params.unpack()
            with open(OUT, "a", encoding="utf-8") as f:
                f.write(record(app, summary, body, hints) + "\n")
            counter[0] += 1
            inv.return_value(GLib.Variant("(u)", (counter[0],)))
        elif method == "GetCapabilities":
            inv.return_value(GLib.Variant("(as)", (["body"],)))
        elif method == "GetServerInformation":
            inv.return_value(GLib.Variant("(ssss)", ("desk-sink", "blackup", "1", "1.2")))
        else:
            inv.return_value(None)

    def on_bus(conn, name):
        node = Gio.DBusNodeInfo.new_for_xml(XML)
        conn.register_object("/org/freedesktop/Notifications", node.interfaces[0], on_call, None, None)

    Gio.bus_own_name(Gio.BusType.SESSION, "org.freedesktop.Notifications", Gio.BusNameOwnerFlags.NONE,
                     on_bus, None, lambda *a: sys.exit("cannot own org.freedesktop.Notifications"))
    GLib.MainLoop().run()


if __name__ == "__main__":
    main()
