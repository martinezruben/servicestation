// Prueba de interfaz del panel: navegador real contra bin/pos + bin/sim-fcc.
// Lo arranca herramientas/ui-panel/run.sh, que pasa: URL, clave de la terminal, PIN temporal del gerente.
const { chromium } = require('playwright');
const assert = require('node:assert/strict');

const [, , URL, CLAVE, PIN_TEMP] = process.argv;
const PIN = '7391';
const errores = [];
let n = 0;
const paso = t => console.log(`  ok   ${++n}. ${t}`);

async function api(metodo, ruta, token, cuerpo) {
  const r = await fetch(URL + '/v1' + ruta, {
    method: metodo,
    headers: { 'X-Terminal-Key': CLAVE, ...(token ? { Authorization: 'Bearer ' + token } : {}), 'Content-Type': 'application/json' },
    body: cuerpo ? JSON.stringify(cuerpo) : undefined,
  });
  return { status: r.status, data: await r.json().catch(() => ({})) };
}

(async () => {
  const b = await chromium.launch({ executablePath: process.env.PW_CHROME || undefined, args: ['--no-sandbox'] });
  const ctx = await b.newContext({ viewport: { width: 1280, height: 900 } });
  const p = await ctx.newPage(); global.__p = p;
  p.on('console', m => { if (m.type() === 'error') errores.push('console: ' + m.text()); });
  p.on('pageerror', e => errores.push('pageerror: ' + e.message));

  // 1. login: clave de la terminal → PIN temporal → cambio obligatorio
  await p.goto(URL + '/panel/');
  // el navegador muestra su ID para darlo de alta en el BOS y acepta un código de registro de 6 dígitos
  const idNav = (await p.locator('.id-dispositivo').textContent()).trim();
  if (!/^web:[0-9a-f]{12}$/.test(idNav)) throw new Error('ID de navegador inesperado: ' + idNav);
  await p.fill('input[aria-label^="Código de registro"]', '123456'); // sin terminal dada de alta: el POS lo rechaza y no se avanza
  await p.waitForSelector('.error-banda');
  await p.fill('input[type=password]', CLAVE); await p.click('text=Continuar');
  await p.fill('input[type=password]', PIN_TEMP); // entra solo al 4.º dígito, sin botón
  paso('login con PIN temporal');
  await p.waitForSelector('h1:has-text("Cambia tu PIN")');
  const campos = p.locator('input[type=password]');
  await campos.nth(0).fill(PIN_TEMP); await campos.nth(1).fill(PIN);
  await p.click('button:has-text("Cambiar PIN")');
  await p.waitForSelector('button.cara');
  paso('cambio de PIN y tablero');

  // 2. tablero: 4 caras libres y en vivo por WebSocket
  assert.equal(await p.locator('button.cara').count(), 4);
  await p.waitForSelector('#chip-vivo:has-text("En vivo")', { timeout: 8000 });
  await p.waitForSelector('#chip-fusion:has-text("Fusion conectado")');
  paso('4 caras, Fusion conectado y chip "En vivo" (WebSocket con ticket)');

  // 3. sin turno el POS no deja vender: el error se muestra tal cual
  await p.click('button.cara >> nth=0');
  await p.click('button:has-text("Autorizar RD$")');
  await p.waitForSelector('.error-banda');
  errores.length = 0; // el navegador registra el 409 esperado de esta prueba; desde aquí no debe haber ningún error
  paso('preautorizar sin turno muestra el error del POS');

  // 4. con turno (se abre por API: es de la terminal de pista), preautorizar desde el panel
  // (una sola sesión por terminal: se usa el token de la propia página, no se abre otra sesión)
  const tok = await p.evaluate(() => sessionStorage.getItem('panel_token'));
  assert.ok(tok, 'la página no guardó token');
  assert.equal((await api('POST', '/turnos', tok, { caras: [1, 2] })).status, 201);
  await p.click('button.cara >> nth=1'); await p.click('button.cara >> nth=0'); // repinta el contexto
  await p.fill('input[aria-label="Otro monto en pesos"]', '750');
  await p.waitForTimeout(2600); // dos sondeos: no debe perder lo escrito
  assert.equal(await p.inputValue('input[aria-label="Otro monto en pesos"]'), '750');
  paso('"Otro monto" conserva lo escrito entre actualizaciones');
  await p.click('button:has-text("Autorizar RD$ 750")');
  await p.waitForSelector('.ok-banda, .error-banda');
  assert.equal(await p.locator('.error-banda').count(), 0, 'error al preautorizar: ' + await p.locator('.error-banda').allTextContents());
  paso('preautorizar RD$ 750 desde el panel');

  // 5. el simulador despacha y cuelga: la cara pasa a "Por cobrar" y se cobra desde el panel
  await p.waitForSelector('button:has-text("Cobrar RD$ 750.00")', { timeout: 15000 });
  await p.waitForSelector('button.cara.cobrar');
  paso('la cara pasa a "Por cobrar" sin recargar');
  await p.click('button:has-text("Cobrar RD$ 750.00")');
  await p.waitForSelector('text=Hecho.');
  const vs = await api('GET', '/ventas?limite=5', tok);
  assert.equal(vs.data.ventas[0].estado, 'CERRADA');
  assert.equal(vs.data.ventas[0].monto, 750);
  paso('cobro desde el panel: venta CERRADA por RD$ 750');

  // 5b. reporte de ventas: la venta cobrada aparece y el CSV se descarga
  await p.click('nav button:has-text("Reportes")');
  await p.waitForSelector('tr.total');
  assert.match(await p.locator('tr.total').innerText(), /750\.00/);
  await p.selectOption('main select', 'pago');
  await p.waitForSelector('td:has-text("efectivo")');
  const [descarga] = await Promise.all([p.waitForEvent('download'), p.click('button:has-text("Descargar CSV")')]);
  assert.match(descarga.suggestedFilename(), /^ventas-pago-\d{4}-\d{2}-\d{2}-a-\d{4}-\d{2}-\d{2}\.csv$/);
  paso('reporte de ventas por método de pago y descarga de CSV');

  // 6. las demás vistas cargan con datos del POS
  for (const [boton, texto] of [['Lecturas', 'Lecturas de totalizadores'], ['Sync', 'Sincronización y conexiones'], ['Config', 'Configuración del FCC'],
    ['Ventas', 'Ventas'], ['Turnos', 'Mi turno'], ['Precios', 'Precios'], ['Accesos', 'Usuarios']]) {
    await p.click(`nav button:has-text("${boton}")`);
    await p.waitForSelector(`main h1:has-text("${texto}"), main h2:has-text("${texto}")`);
    assert.equal(await p.locator('.error-banda').count(), 0, 'error en ' + boton);
  }
  paso('Lecturas, Sync, Config, Ventas, Turnos, Precios y Accesos cargan sin errores');

  await p.click('nav button:has-text("Turnos")');
  await p.click('main button:has-text("Cuadre")');
  await p.waitForSelector('main h2:has-text("Cuadre por combustible")');
  await p.waitForSelector('main h2:has-text("Cuadre por cara")');
  assert.equal(await p.locator('.error-banda').count(), 0, 'error en cuadre');
  paso('cuadre por combustible y por cara en Turnos');

  await p.click('nav button:has-text("Tanques")');
  await p.waitForSelector('main progress.nivel');
  assert.equal(await p.locator('main progress.nivel').count(), 3, 'tres tanques del simulador');
  assert.equal(await p.locator('main progress.nivel.bajo').count(), 1, 'el tanque 2 está bajo');
  assert.ok(await p.locator('main .chip:has-text("Nivel bajo")').count() === 1);
  assert.equal(await p.locator('.error-banda').count(), 0, 'error en tanques');
  paso('tanques de la TG simulada con alerta de nivel bajo');

  // 7. móvil: sin desborde horizontal
  await p.setViewportSize({ width: 390, height: 800 });
  await p.click('nav button:has-text("Tablero")');
  await p.waitForSelector('button.cara');
  await p.waitForTimeout(300);
  const desborde = await p.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  assert.ok(desborde <= 1, 'desborde horizontal en móvil: ' + desborde + ' px');
  paso('móvil sin desborde horizontal');

  // 8. salir
  await p.click('button:has-text("Salir")');
  await p.waitForSelector('input[type=password]');
  paso('salir vuelve a pedir el PIN');

  await b.close();
  assert.deepEqual(errores, [], 'errores de consola (CSP incluida):\n' + errores.join('\n'));
  paso('sin errores de consola ni violaciones de CSP');
  console.log('UI PANEL: TODO OK');
})().catch(async e => {
  console.error('FALLA:', e.message);
  try { console.error('CONTEXTO:\n' + await global.__p.evaluate(() => (document.querySelector('aside.contexto') || document.body).innerText)); } catch {}
  process.exit(1);
});
