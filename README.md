# clxtch.dev · SOTF Server Manager

Version **0.1.2**. An open-source Windows desktop app for Sons of the Forest dedicated servers, published by [clxtch.dev](https://clxtch.dev). The manager source is [MIT licensed](LICENSE).

## Run the Windows build

1. Extract the Windows x64 ZIP on your server PC and double-click **clxtch-sotf-manager.exe**. It opens a desktop window with a local session already signed in. Use Windows Server with Desktop Experience for the GUI.
2. If the desktop window cannot start because WebView2 is missing, install the [Microsoft Edge WebView2 Evergreen Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) and reopen it.
3. Select **New server**. Give the instance a name and three unique UDP ports. **Create, install & start** downloads Valve SteamCMD, installs app 2465200 anonymously, and starts the server once Steam confirms the installation.
4. Check **Console** for the game's startup checks. In the game's server browser, find the name you configured. Change **LAN access only** in **Settings** for internet play and allow or forward the three configured UDP ports through your firewall and router. The dashboard itself listens on loopback.

Minimize the app to keep hosting. Closing it asks before stopping active servers. To host from a console and use a browser, use **Start-SOTF-Manager.cmd** instead. It opens the loopback URL and prints the sign-in password. Run one app or console host at a time.

The manager supports multiple instances on one Windows x64 host. Each instance has its own game install, user data, ports, backups and mods. Default data lives at `%LOCALAPPDATA%\clxtch\SOTF-Manager`. To choose a different data directory, pass `-data "D:\SOTF Manager"` to the launcher. The manager password is kept in `panel-password.txt` under that directory. Stop the manager before deleting that file to rotate the password. Restarting clears browser sessions.

The **Ready** badge follows the game's world-loaded message. Overview shows when the process started and the latest autosave the manager observed. Use the game server browser to confirm player access. Normal stop sends a Windows console break. Wait for an autosave before stopping or restarting. Force stop and closing the hosting console can lose progress since the last save.

In **Settings → Startup**, enable autostart for an installed instance if it should boot whenever the manager opens. In **Overview**, use **Back up & restart** to make a stopped-world snapshot and bring a ready server back online in one operation. If the backup fails after shutdown, the manager still attempts to restart the server and records the error under **Activity**. The activity tab stores the last 60 completed operations per server across app restarts.

Upgrading from 0.0.1 uses the same data directory. Close the old manager before opening 0.1.2 and run it under the same Windows account to access existing instances.

## Install mods

1. Stop the instance. Open **Mods** and select **Install RedLoader**. The manager installs the pinned Windows package from the RedLoader project.
2. Open **Mod browser**, choose a target, and search the built-in dedicated-server catalog. Each item links to its source and shows whether clients also need the same mod version.
3. Select **Install mod**, confirm the version, and start the server after installation. Follow the game's console to check that RedLoader and the mod loaded.

The catalog includes pinned, author-listed dedicated-server packages from [SOTF Mods](https://sotf-mods.com/mods). The manager verifies SHA-256 before extraction. Packages are fetched from the original publishers and are never shipped in this repository.

For other mods, use **Import mod ZIP** with a trusted ZIP containing one RedLoader DLL and its matching manifest folder, optionally wrapped in `Mods/`. Packages requiring a dependency resolver, client-only packages and other loaders need separate handling. The manager refuses to overwrite unmanaged files. Removing an installed mod removes that mod's managed DLL and folder. Back up your world before changing mods on an existing save.

Install the prerequisites listed by [RedLoader](https://github.com/ToniMacaroni/RedLoader#requirements) on your host. Game patches can change loader and mod compatibility. Confirm that your chosen version works before updating a public server.

## Back up a world

Stop the game, then use **Backups → Create backup** after the first autosave. The ZIP contains the instance's complete `Saves` tree. You can download it from the dashboard. Restoring an existing backup takes a fresh backup of the current saves first. The saved-world archives do not include mods or host configuration.

## Build from source

Install Go 1.26 or newer on Windows x64, open PowerShell in the checkout, and run:

```powershell
go test -race ./...
.\build.ps1
```

Run regular `go test ./...` if the host has no C compiler for the race detector. The build script writes the Windows ZIP into `bin` with the desktop app, console host, and license notices. The manager embeds the dashboard. It does not need Node.js or a database. Source tests can run on other operating systems. Game installation and hosting are supported by this build on Windows x64.

- [Endnight dedicated server setup and configuration](https://steamcommunity.com/sharedfiles/filedetails/?id=2992700419)
- [Valve SteamCMD](https://developer.valvesoftware.com/wiki/SteamCMD)
- [RedLoader dedicated-server installation](https://github.com/ToniMacaroni/RedLoader#dedicated-server-installation)
