# Sonda del Fusion (laboratorio)
Programa de línea de comandos, solo lectura. Corre en un equipo de la misma red que el Fusion.

1. Mac Apple silicon: `sonda-darwin-arm64`; Mac Intel: `sonda-darwin-amd64`. En Mac: `chmod +x sonda-darwin-arm64` y, si macOS lo bloquea, clic derecho > Abrir.
2. Descubrir puertos:  `./sonda-darwin-arm64 -host 192.168.1.20 -modo puertos`
3. Router (3011):      `./sonda-darwin-arm64 -host 192.168.1.20 -modo router -escuchar 60`
4. FDC (XML):          `./sonda-darwin-arm64 -host 192.168.1.20 -modo fdc -puerto 4710 -escuchar 60`
Cambia `-host` por la IP real. Cada corrida crea `sonda.log` en la carpeta actual: envíamelo completo.
Mientras escucha (-escuchar), mueve un surtidor con una venta de prueba para capturar eventos reales.
Si FDC pide autenticación, aparecerá un error de AuthentificationError en el log; no es falla de la sonda.
