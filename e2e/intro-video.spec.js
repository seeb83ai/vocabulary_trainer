// @ts-check
import { test, expect } from '@playwright/test';
import { captureForPR } from './helpers/screenshot.js';

const dialog = page => page.locator('#intro-video-dialog');
const video = page => page.locator('#intro-video-player');

test.describe('Intro video on the landing page', () => {
  test('the preview is above the demo box with the same width and opens the video large', async ({ page }) => {
    await page.goto('/');

    const preview = page.locator('#intro-video-open');
    await expect(preview).toBeVisible();
    const previewBox = await preview.boundingBox();
    const demoBox = await page.locator('#demo-section').boundingBox();
    expect(previewBox.width).toBeCloseTo(demoBox.width, 0);
    expect(previewBox.x).toBeCloseTo(demoBox.x, 0);
    expect(previewBox.y + previewBox.height).toBeLessThanOrEqual(demoBox.y);
    await expect(preview.locator('img')).toHaveJSProperty('complete', true);
    expect(await preview.locator('img').evaluate(img => img.naturalWidth)).toBeGreaterThan(0);
    await captureForPR(page, 'landing-intro-video-preview');

    await preview.click();
    await expect(dialog(page)).toBeVisible();
    await expect(video(page)).toHaveAttribute('src', '/landing/video/intro.mp4');
    const videoBox = await video(page).boundingBox();
    expect(videoBox.width).toBeGreaterThan(previewBox.width * 2);
  });

  for (const [name, viewport, file] of [
    ['a phone held upright gets the portrait video', { width: 390, height: 844 }, 'intro-mobile.mp4'],
    ['a phone held sideways gets the normal video', { width: 844, height: 390 }, 'intro.mp4'],
    ['a large portrait screen gets the normal video', { width: 1080, height: 1920 }, 'intro.mp4'],
  ]) {
    test(name, async ({ page }) => {
      await page.setViewportSize(viewport);
      await page.goto('/');
      await page.locator('#intro-video-open').click();
      await expect(video(page)).toHaveAttribute('src', `/landing/video/${file}`);

      // The whole player fits on the screen, in the shape of its video.
      const box = await video(page).boundingBox();
      expect(box.x).toBeGreaterThanOrEqual(0);
      expect(box.y).toBeGreaterThanOrEqual(0);
      expect(box.x + box.width).toBeLessThanOrEqual(viewport.width);
      expect(box.y + box.height).toBeLessThanOrEqual(viewport.height);
      expect(box.width / box.height).toBeCloseTo(file === 'intro.mp4' ? 16 / 9 : 9 / 16, 1);
    });
  }

  for (const [name, close] of [
    ['the close button', page => page.locator('#intro-video-close').click()],
    ['Escape', page => page.keyboard.press('Escape')],
    ['a click next to the video', page => page.mouse.click(5, 5)],
  ]) {
    test(`${name} closes the video and stops it`, async ({ page }) => {
      await page.goto('/');
      await page.locator('#intro-video-open').click();
      await expect(dialog(page)).toBeVisible();

      await close(page);
      await expect(dialog(page)).toBeHidden();
      // Without a source the sound stops and the browser ends the download.
      await expect(video(page)).not.toHaveAttribute('src');
      await expect(page.locator('#intro-video-open')).toBeFocused();
    });
  }

  test('the German and Chinese page say that the video is in English', async ({ page }) => {
    await page.goto('/');
    const preview = page.locator('#intro-video-open');
    await expect(preview).toHaveAccessibleName('See how it works 2 min');

    await page.locator('#lang-select').selectOption('de');
    await expect(preview).toHaveAccessibleName('So funktioniert es 2 Min. · auf Englisch');

    await page.locator('#lang-select').selectOption('zh');
    await expect(preview).toHaveAccessibleName('看看怎么用 2 分钟 · 英语');
    await preview.click();
    await expect(page.locator('#intro-video-close')).toHaveAccessibleName('关闭');
  });

  for (const [file, viewport] of [
    ['intro.mp4', { width: 1280, height: 720 }],
    ['intro-mobile.mp4', { width: 390, height: 844 }],
  ]) {
    test(`${file} loads only after the click and plays`, async ({ page }) => {
      const requests = [];
      page.on('request', r => { if (r.url().endsWith('.mp4')) requests.push(new URL(r.url()).pathname); });
      await page.setViewportSize(viewport);
      await page.goto('/', { waitUntil: 'networkidle' });
      expect(requests).toEqual([]);

      await page.locator('#intro-video-open').click();
      await expect.poll(() => video(page).evaluate(v => v.currentTime)).toBeGreaterThan(0.5);
      expect(new Set(requests)).toEqual(new Set([`/landing/video/${file}`]));
      // Jump to a late scene: the server must answer range requests.
      await video(page).evaluate(v => { v.currentTime = 100; });
      await expect.poll(() => video(page).evaluate(v => !v.seeking && v.currentTime)).toBeGreaterThan(100);
      await captureForPR(page, `landing-${file.replace('.mp4', '')}-video-open`);
    });
  }

  test('on a phone, the demo link goes past the preview to the demo box', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/');
    await page.getByRole('link', { name: 'Try five cards first' }).click();
    await expect(page.locator('#demo-section')).toBeInViewport({ ratio: 0.9 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
    await page.locator('#intro-video-open').scrollIntoViewIfNeeded();
    await captureForPR(page, 'landing-intro-video-preview-phone');
  });
});
