# HopLink

HopLink helps you set up a connection through several Linux servers. Add servers, connect them on the map, and click Apply — the app will install and configure HopLink on them.

![HopLink icon](assets/hoplink-icon.png)

[Русский](README.md)

## Download

**[Download the latest version for Windows](https://github.com/Camyil-89/HopLink/releases/latest/download/desktop-hoplink-windows.zip)**

[All releases and downloads for other systems](https://github.com/Camyil-89/HopLink/releases/latest).

Download the ZIP archive and extract all of it. On Windows, run `deploy/HopLink.exe`. Keep the folder structure: the files alongside `deploy` are needed to install HopLink on your servers.

## What you need

- Download the [HopLink desktop version for your system](https://github.com/Camyil-89/HopLink/releases/latest) and extract the archive.
- Have working SSH access to Debian-based servers.

## Features

- Build routes on a map.
- Access the internet through the last server or through the first server according to your rules.
- Keep separate settings and users for each route.
- Get ready-to-use connection links for Hysteria2 clients.

## Route options

The first node is the server your client connects to. The last node is the server where traffic exits to the internet.

**Short route:**

```text
Client → Server 1 → Server 2 → Internet
```

**With intermediate servers:**

```text
Client → Server 1 → Server 2 → … → Last server → Internet
```

**HY2 cascade with an exit on the first node:**

```text
Client → Server 1 ── matching rules ───────────────→ Internet
             └───── everything else → … → Last server → Internet
```

For example, you can send selected websites through the first server in Russia and everything else through the last server abroad.

## First launch

1. Open HopLink and add servers to the library: enter their addresses and SSH credentials.
2. Create a route. Drag servers onto the map and connect them in order from first to last. Assign the entry and exit nodes.
3. In the route settings, choose a chain mode using one of the examples below and check the port.
4. Add a user in the Users tab («Пользователи»).
5. Click Apply («Применить») and wait for installation to finish. On the first connection, check and confirm the servers' SSH host keys.
6. Click Show links («Показать ссылки») for the user. Copy the link and import it into Hiddify or another client that supports Hysteria2.

## Setting up UDP relay

Use this mode when all traffic should exit to the internet through the last server.

```text
Client → Server 1 → Server 2 → Internet
                     exit
```

1. Connect the servers on the map: `Server 1 → Server 2`. You can add more servers between them.
2. In Chain mode («Режим цепочки»), select UDP relay («UDP-реле»).
3. Leave Relay transport («Транспорт между реле») set to UDP (default) («UDP (по умолчанию)»).
4. Make sure the selected UDP port is open on every server in the route.
5. Click Apply and connect using the user's link.

This mode does not support a rule-based exit on the first node.

## Setting up an HY2 cascade with an exit on the first node

Use this mode when selected websites should use the first server and everything else should use the last server.

1. Build a route on the map, for example `Server in Russia → Server abroad`.
2. In Chain mode («Режим цепочки»), select HY2 cascade («Каскад HY2»).
3. Under Direct exit rules («Правила прямого выхода»), enter the domains or IP addresses that should use the first server. Put each rule on a separate line:

   ```text
   domain:vk.com
   domain:ya.ru
   ip:203.0.113.10
   ```

   In this example, `vk.com`, `ya.ru`, and their subdomains will use the first node. The IP address is a placeholder — replace it with the address you need or remove the line.

4. Check List URLs («Ссылки на списки»): rules from these lists also send matching traffic through the first node. Keep the suggested lists, enter your own URLs, or clear the field to use only your own rules.
5. If you use lists, choose how often to update them.
6. Click Apply and connect using the user's link.

Traffic matching the rules exits through the first node. Everything else exits through the last node. If you clear both the rules and list URLs, all traffic will go to the last node.

## Where settings are stored

Settings are saved in an encrypted `settings.json` file beside the app. On Windows, this is `deploy/settings.json`. It contains routes, users, and server credentials. Keep it when updating and do not share it with others.

## License

[GNU Affero General Public License v3.0](LICENSE).
