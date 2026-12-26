export async function touch(cdp, type, ...touchPoints) {
  await cdp.send('Input.dispatchTouchEvent', { type, touchPoints });
}

export async function longPressSelect(page, cdp, target) {
  await target.scrollIntoViewIfNeeded();
  const box = await target.boundingBox();
  await touch(cdp, 'touchStart', { x: box.x + 12, y: box.y + 12 });
  const select = page.getByRole('menuitem', { name: 'Select', exact: true });
  await select.waitFor();
  await touch(cdp, 'touchEnd');
  await select.tap();
}
