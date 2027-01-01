"""Makes dmg-layout.DS_Store, the disk image's window as the Finder keeps it:
its size, the icons' places, the background. Run by hand after a change, on a
Mac, with the ds_store and mac_alias packages; dmg.sh only copies the result.

    python3 dmg-layout.py <mounted, writable "Encedo Bridge" volume>

The volume holds .background.tiff, the app and the link to Applications. The
background is found by the volume's name and the file's path, so the result
fits every image dmg.sh makes.
"""
import os
import sys

from ds_store import DSStore
from mac_alias import Alias

volume = sys.argv[1]
store = os.path.join(volume, ".DS_Store")
with DSStore.open(store, "w+") as d:
    d["."]["vSrn"] = ("long", 1)
    d["."]["bwsp"] = {
        # the picture and the title bar; a path bar, shown if the person has it
        # on, covers the empty bottom
        "WindowBounds": "{{200, 200}, {660, 458}}",
        "ContainerShowSidebar": False,
        "ShowPathbar": False,
        "ShowSidebar": False,
        "ShowStatusBar": False,
        "ShowTabView": False,
        "ShowToolbar": False,
        "SidebarWidth": 0,
    }
    d["."]["icvp"] = {
        "viewOptionsVersion": 1,
        "arrangeBy": "none",
        "backgroundType": 2,
        "backgroundColorRed": 1.0,
        "backgroundColorGreen": 1.0,
        "backgroundColorBlue": 1.0,
        "backgroundImageAlias": Alias.for_file(os.path.join(volume, ".background.tiff")).to_bytes(),
        "gridOffsetX": 0.0,
        "gridOffsetY": 0.0,
        "gridSpacing": 100.0,
        "iconSize": 128.0,
        "labelOnBottom": True,
        "showIconPreview": False,
        "showItemInfo": False,
        "textSize": 13.0,
    }
    d["Encedo Bridge.app"]["Iloc"] = (170, 190)
    d["Applications"]["Iloc"] = (490, 190)
