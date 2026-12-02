# Flujo de trabajo
- `main` está protegida: todo cambio entra por Pull Request con CI en verde y una revisión.
- Rama por cambio: `feat/…`, `fix/…`, `docs/…`.
- Commits pequeños y en español, en imperativo ("Agrega cierre de turno").
- Cambios que tocan ventas, cobros, permisos o el Fusion llevan prueba nueva.
- Nunca se suben PIN, claves de terminal (`tk_…`), bases de datos ni logs de laboratorio con datos reales.
- Contratos (`contratos/openapi.yaml`) se actualizan en el mismo PR que cambia la API.
