<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { isCompositionKey, isEditing } from '../lib/hotkeys';
  import {
    cellRect,
    clampCamera,
    classifyRelatedItems,
    computeAffinityArcs,
    computeGridMetrics,
    computeIslandLabels,
    computeTerritoryGeometry,
    filterSemanticCells,
    findNeighborCell,
    fitCamera,
    fitTopicCamera,
    focusCellCamera,
    getTopicColorToken,
    islandLabelOpacity,
    lodTierForZoom,
    panCamera,
    reframeCameraOnResize,
    resolveSemanticGridPalette,
    scaledCellRect,
    stepZoomMultiplier,
    visibleCellsForViewport,
    zoomAroundPoint,
    zoomBounds,
    zoomMultiplier,
    type ArrowDirection,
    type CameraState,
    type ClassifiedRelated,
    type ViewportSize
  } from '../lib/semanticGrid';
  import type { BuiltinThemeId } from '../lib/theme';
  import type {
    Attachment,
    Item,
    LinkEmbed,
    NavTarget,
    SemanticGridCell,
    SemanticGridMode,
    SemanticGridResponse,
    SemanticGridTopic
  } from '../lib/types';
  import Icon from './Icon.svelte';
  import SemanticGridCellView from './SemanticGridCell.svelte';
  import SemanticGridDetail from './SemanticGridDetail.svelte';
  import SemanticGridToolbar from './SemanticGridToolbar.svelte';

  let {
    data,
    loading = false,
    error = null,
    unsupported = false,
    mode,
    onModeChange,
    themeKey,
    quietMode = false,
    activeNavKind,
    selectedItemId = null,
    inspecting = false,
    selectedIds = new Set<string>(),
    selectedPosts = [],
    selectedAttachments = [],
    storageAvailable = true,
    storageVolumeLabel = '',
    onReconnectStorage,
    onRetry,
    onSwitchToGrid,
    onFocusItem,
    onSelectFiles,
    onOpenLightbox,
    onOpenReader,
    onInspectItem,
    onJumpItem,
    onJumpChannel,
    onClickTag,
    onAddToShelf,
    onAddItemsToShelf,
    onDownloadAttachment,
    onItemContextMenu,
    onAttachmentContextMenu,
    onDragError
  }: {
    data: SemanticGridResponse | null;
    loading?: boolean;
    error?: string | null;
    unsupported?: boolean;
    mode: SemanticGridMode;
    onModeChange: (mode: SemanticGridMode) => void;
    themeKey: BuiltinThemeId;
    quietMode?: boolean;
    activeNavKind?: NavTarget['kind'];
    selectedItemId?: string | null;
    inspecting?: boolean;
    selectedIds?: Set<string>;
    selectedPosts?: Item[];
    selectedAttachments?: Attachment[];
    storageAvailable?: boolean;
    storageVolumeLabel?: string;
    onReconnectStorage?: () => Promise<void> | void;
    onRetry?: () => void;
    onSwitchToGrid?: () => void;
    onFocusItem?: (item: Item | null) => void;
    onSelectFiles?: (files: Attachment[], posts?: Item[]) => void;
    onOpenLightbox: (att: Attachment, item: Item) => void;
    onOpenReader?: (link: LinkEmbed) => void;
    onInspectItem: (item: Item, attachmentId?: string | null) => void;
    onJumpItem: (item: Item) => void;
    onJumpChannel: (slug: string) => void;
    onClickTag?: (tag: string) => void;
    onAddToShelf: (item: Item, att?: Attachment) => void;
    onAddItemsToShelf: (items: Item[]) => void;
    onDownloadAttachment?: (att: Attachment) => void;
    onItemContextMenu?: (e: MouseEvent, item: Item) => void;
    onAttachmentContextMenu?: (e: MouseEvent, att: Attachment, item: Item) => void;
    onDragError?: (msg: string) => void;
  } = $props();

  // Silence unused prop warning while honoring contract signature cleanly.
  $effect(() => { void activeNavKind; });

  let rootEl = $state<HTMLElement | null>(null);
  let toolbarRef = $state<ReturnType<typeof SemanticGridToolbar> | null>(null);
  let viewportEl = $state<HTMLDivElement | null>(null);
  let viewport = $state.raw<ViewportSize>({ width: 0, height: 0 });
  let themeRevision = $state(0);

  $effect(() => {
    if (typeof window === 'undefined') return;
    const bump = () => { themeRevision += 1; };
    window.addEventListener('wzyrm-theme-changed', bump);
    const observer = typeof MutationObserver === 'function' ? new MutationObserver(bump) : null;
    observer?.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['data-theme', 'data-custom-theme', 'class']
    });
    return () => {
      window.removeEventListener('wzyrm-theme-changed', bump);
      observer?.disconnect();
    };
  });

  const palette = $derived.by(() => {
    void themeRevision;
    const tk = themeKey;
    if (typeof window === 'undefined' || typeof getComputedStyle !== 'function') {
      return resolveSemanticGridPalette(tk);
    }
    const el = rootEl ?? document.documentElement;
    const isCustomTheme = Boolean(document.documentElement.dataset.customTheme);
    return resolveSemanticGridPalette(tk, getComputedStyle(el), { isCustomTheme });
  });

  let activeTopicId = $state<string | null>(null);
  let hoveredTopicId = $state<string | null>(null);
  let hoveredCellId = $state<string | null>(null);
  let settledHoverId = $state<string | null>(null);
  let hoverTimer: ReturnType<typeof setTimeout> | undefined;
  let hoveredRelatedId = $state<string | null>(null);
  let selectedId = $state<string | null>(null);
  let query = $state('');
  let helpOpen = $state(false);
  let reconnecting = $state(false);

  let camera = $state.raw<CameraState>({ tx: 0, ty: 0, scale: 1 });
  let layoutScale = $state<number>();
  let zoomEnd = 0;
  let baseScale = $state(1);
  let userMovedCamera = $state(false);
  let animRaf = 0;
  let animTarget: CameraState | null = null;
  let lastDatasetKey = '';
  let lastExternalSelectedId: string | null | undefined = undefined;

  const cells = $derived<SemanticGridCell[]>(data?.cells ?? []);
  const topics = $derived<SemanticGridTopic[]>(data?.topics ?? []);
  const cellById = $derived(new Map(cells.map((c) => [c.item_id, c])));
  const topicById = $derived(new Map(topics.map((t) => [t.id, t])));
  const metrics = $derived(computeGridMetrics(data?.cols ?? 0, data?.rows ?? 0, cells.length));
  const preferDominant = $derived(mode === 'color');

  const filterState = $derived(
    filterSemanticCells(cells, topics, { topicId: activeTopicId, query })
  );

  const selectedCell = $derived(selectedId ? cellById.get(selectedId) ?? null : null);
  const selectedTopic = $derived(selectedCell ? topicById.get(selectedCell.topic_id) ?? null : null);
  const activeTopic = $derived(activeTopicId ? topicById.get(activeTopicId) ?? null : null);

  const camScale = $derived(layoutScale ?? camera.scale);
  const worldW = $derived(Math.max(0, Math.round(metrics.worldWidth * camScale)));
  const worldH = $derived(Math.max(0, Math.round(metrics.worldHeight * camScale)));

  const territory = $derived(computeTerritoryGeometry(cells, metrics, camScale));
  const islandLabels = $derived(computeIslandLabels(topics, metrics, camScale));

  const currentZoomMult = $derived(zoomMultiplier(camera.scale, baseScale));
  const bounds = $derived(zoomBounds(baseScale));
  const renderedCellW = $derived(metrics.cellWidth * camScale);
  const lod = $derived(lodTierForZoom(zoomMultiplier(camScale, baseScale), renderedCellW, cells.length));
  const labelOpacity = $derived(islandLabelOpacity(currentZoomMult));
  const directDragEnabled = $derived(currentZoomMult <= 1.06);
  const canZoomOut = $derived(camera.scale > bounds.minScale + 0.01);
  const canZoomIn = $derived(camera.scale < bounds.maxScale - 0.01);
  const isResettable = $derived(userMovedCamera || Math.abs(currentZoomMult - 1) > 0.06);

  const relatedItems = $derived(
    classifyRelatedItems(selectedCell, cellById, topicById, filterState.matchingIds, filterState.hasFilter)
  );

  const affinitySource = $derived(
    selectedCell ?? (settledHoverId ? cellById.get(settledHoverId) ?? null : null)
  );
  const affinityArcs = $derived(
    computeAffinityArcs(affinitySource, cellById, metrics, filterState.matchingIds, filterState.hasFilter, camScale)
  );
  const affinityScores = $derived.by(() => {
    const map = new Map<string, number>();
    for (const arc of affinityArcs) map.set(arc.targetId, arc.score);
    return map;
  });
  const pinnedCellIds = $derived.by(() => {
    const ids = new Set<string>();
    if (selectedId) ids.add(selectedId);
    for (const arc of affinityArcs) ids.add(arc.targetId);
    return ids;
  });
  const visibleCells = $derived(
    viewport.width ? visibleCellsForViewport(cells, metrics, camera, viewport, {
      overscanPx: 128,
      pinnedIds: pinnedCellIds
    }) : []
  );

  const footerTopic = $derived(activeTopic ?? selectedTopic);

  const datasetKey = $derived(
    data ? `${data.seq}:${data.mode}:${data.cols}x${data.rows}:${cells.length}:${topics.length}` : 'empty'
  );

  function handleCellHover(cell: SemanticGridCell | null) {
    const nextId = cell?.item_id ?? null;
    hoveredCellId = nextId;
    clearTimeout(hoverTimer);
    if (!nextId) {
      settledHoverId = null;
      return;
    }
    if (selectedId) {
      settledHoverId = null;
      return;
    }
    hoverTimer = setTimeout(() => {
      if (hoveredCellId === nextId && !selectedId) {
        settledHoverId = nextId;
      }
    }, 160);
  }

  function sharpen() {
    clearTimeout(zoomEnd);
    layoutScale = undefined;
  }

  // Keep hit testing and culling live. Rebuild screen-space contours and tile detail at rest.
  function zoomTo(next: CameraState) {
    if (next.scale !== camera.scale) {
      layoutScale ??= camera.scale;
      // Don't populate a zoomed-out map with hundreds of detail cards.
      if (next.scale < layoutScale * 0.6) layoutScale = Math.min(next.scale, baseScale);
      clearTimeout(zoomEnd);
      zoomEnd = window.setTimeout(sharpen, 85);
    }
    camera = next;
  }

  function stopCameraAnimation() {
    if (animRaf) {
      cancelAnimationFrame(animRaf);
      animRaf = 0;
      sharpen();
    }
    animTarget = null;
  }

  function animateCameraTo(target: CameraState, animate: boolean) {
    stopCameraAnimation();
    const reducedMotion =
      typeof window !== 'undefined' &&
      window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
    if (
      !animate ||
      reducedMotion ||
      typeof requestAnimationFrame !== 'function' ||
      (Math.abs(camera.tx - target.tx) < 0.5 &&
        Math.abs(camera.ty - target.ty) < 0.5 &&
        Math.abs(camera.scale - target.scale) < 0.001)
    ) {
      sharpen();
      camera = target;
      return;
    }
    const start = { ...camera };
    const startAt = performance.now();
    const duration = 140;
    animTarget = target;
    // A zoom-out already knows the final detail level before new rows appear.
    if (target.scale < start.scale) layoutScale = target.scale;
    const step = (now: number) => {
      const t = Math.max(0, Math.min(1, (now - startAt) / duration));
      const ease = 1 - (1 - t) ** 3;
      zoomTo({
        tx: start.tx + (target.tx - start.tx) * ease,
        ty: start.ty + (target.ty - start.ty) * ease,
        scale: start.scale + (target.scale - start.scale) * ease
      });
      if (t < 1) {
        animRaf = requestAnimationFrame(step);
      } else {
        animRaf = 0;
        animTarget = null;
        sharpen();
        camera = target;
      }
    };
    animRaf = requestAnimationFrame(step);
  }

  function applyFit(animate = false) {
    if (viewport.width <= 0 || viewport.height <= 0 || metrics.worldWidth <= 0) return;
    const fitted = fitCamera(metrics, viewport, 22);
    baseScale = fitted.baseScale;
    userMovedCamera = false;
    animateCameraTo(selectedCell ? focusCellCamera(selectedCell, fitted.camera, metrics, viewport) : fitted.camera, animate);
  }

  // Sync external selectedItemId prop when parent sets one explicitly.
  $effect(() => {
    if (selectedItemId !== lastExternalSelectedId) {
      lastExternalSelectedId = selectedItemId;
      if (selectedItemId && cellById.has(selectedItemId)) {
        selectedId = selectedItemId;
      } else if (selectedItemId === null) {
        selectedId = null;
      }
    }
  });

  // Clean up stale filters/selections when dataset changes & auto-fit new layouts.
  $effect(() => {
    const key = datasetKey;
    if (key === lastDatasetKey) return;
    lastDatasetKey = key;
    untrack(() => {
      stopCameraAnimation();
      sharpen();
      if (activeTopicId && !topicById.has(activeTopicId)) activeTopicId = null;
      if (selectedId && !cellById.has(selectedId)) {
        selectedId = null;
        onFocusItem?.(null);
      }
      hoveredCellId = null;
      settledHoverId = null;
      clearTimeout(hoverTimer);
      hoveredTopicId = null;
      hoveredRelatedId = null;
      if (viewport.width > 0 && viewport.height > 0 && metrics.worldWidth > 0) {
        if (activeTopicId) {
          const t = topicById.get(activeTopicId);
          if (t) {
            const fitted = fitCamera(metrics, viewport, 22);
            baseScale = fitted.baseScale;
            camera = fitTopicCamera(t.bounds, metrics, viewport, baseScale);
            userMovedCamera = true;
            return;
          }
        }
        applyFit(false);
      }
    });
  });

  // Measure live canvas viewport with ResizeObserver & keep map cleanly framed on resize or detail panel open/close.
  $effect(() => {
    const el = viewportEl;
    if (!el) return;
    let lastResize = -Infinity;
    const syncSize = (w: number, h: number) => {
      const nextW = Math.round(w);
      const nextH = Math.round(h);
      if (nextW <= 0 || nextH <= 0) return;
      untrack(() => {
        if (nextW === viewport.width && nextH === viewport.height) return;
        const prevViewport = viewport;
        viewport = { width: nextW, height: nextH };
        if (metrics.worldWidth <= 0) return;
        const reframed = reframeCameraOnResize(
          animTarget ?? camera,
          prevViewport,
          viewport,
          metrics,
          baseScale,
          {
            userMovedCamera,
            selectedCell,
            activeTopicBounds: activeTopic?.bounds ?? null
          }
        );
        baseScale = reframed.baseScale;
        const now = performance.now();
        if (now - lastResize < 140) {
          // Repeatedly restarting the drawer transition leaves a live resize a frame behind.
          stopCameraAnimation();
          zoomTo(reframed.camera);
        } else {
          animateCameraTo(reframed.camera, reframed.shouldAnimate);
        }
        lastResize = now;
      });
    };

    const rect = el.getBoundingClientRect();
    syncSize(rect.width, rect.height);
    const observer = new ResizeObserver((entries) => {
      const box = entries[0]?.contentRect;
      if (box) syncSize(box.width, box.height);
    });
    observer.observe(el);
    return () => {
      observer.disconnect();
      stopCameraAnimation();
      sharpen();
      clearTimeout(hoverTimer);
    };
  });

  // Non-passive wheel handler for smooth 60-240Hz zoom & trackpad panning.
  $effect(() => {
    const el = viewportEl;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      if (metrics.worldWidth <= 0 || viewport.width <= 0) return;
      e.preventDefault();
      stopCameraAnimation();

      const pinch = e.ctrlKey || e.metaKey;
      const mult = zoomMultiplier(camera.scale, baseScale);
      if (!pinch && mult > 1.05 && (Math.abs(e.deltaX) > 2 || e.shiftKey)) {
        camera = panCamera(camera, -e.deltaX, -e.deltaY, metrics, viewport);
        userMovedCamera = true;
        return;
      }

      const rect = el.getBoundingClientRect();
      const factor = Math.exp(-e.deltaY * (pinch ? 0.009 : 0.0022));
      zoomTo(zoomAroundPoint(camera, camera.scale * factor, e.clientX - rect.left, e.clientY - rect.top, metrics, viewport, baseScale));
      userMovedCamera = pinch || Math.abs(zoomMultiplier(camera.scale, baseScale) - 1) > 0.04;
    };

    el.addEventListener('wheel', onWheel, { passive: false });
    return () => el.removeEventListener('wheel', onWheel);
  });

  // Pointer pan + two-finger touch pinch handling.
  let panState: {
    pointerId: number;
    startX: number;
    startY: number;
    lastX: number;
    lastY: number;
    moved: boolean;
  } | null = null;
  let isPanning = $state(false);
  let suppressClick = false;
  const activeTouches = new Map<number, { x: number; y: number }>();
  let pinchState: { dist: number; scale: number } | null = null;

  function onStagePointerDown(e: PointerEvent) {
    if (metrics.worldWidth <= 0 || !viewportEl) return;
    if (e.pointerType === 'touch') {
      activeTouches.set(e.pointerId, { x: e.clientX, y: e.clientY });
      if (activeTouches.size === 2) {
        const pts = [...activeTouches.values()];
        pinchState = {
          dist: Math.max(10, Math.hypot(pts[1].x - pts[0].x, pts[1].y - pts[0].y)),
          scale: camera.scale
        };
        panState = null;
        isPanning = false;
        return;
      }
    }

    const isMiddle = e.button === 1;
    if (!isMiddle && (e.button !== 0 || e.isPrimary === false)) return;

    const target = e.target as Element | null;
    if (target?.closest('[data-semantic-drag-handle], [data-semantic-quick-action]')) return;
    const onCell = !!target?.closest('[data-semantic-cell]');
    // At 1x Fit, left-dragging a cell belongs to wzyrm workspace/OS drag-out.
    if (onCell && !isMiddle && directDragEnabled) return;

    panState = {
      pointerId: e.pointerId,
      startX: e.clientX,
      startY: e.clientY,
      lastX: e.clientX,
      lastY: e.clientY,
      moved: false
    };
  }

  function onStagePointerMove(e: PointerEvent) {
    if (e.pointerType === 'touch' && activeTouches.has(e.pointerId)) {
      activeTouches.set(e.pointerId, { x: e.clientX, y: e.clientY });
      if (activeTouches.size === 2 && pinchState && viewportEl) {
        const pts = [...activeTouches.values()];
        const dist = Math.max(10, Math.hypot(pts[1].x - pts[0].x, pts[1].y - pts[0].y));
        const midX = (pts[0].x + pts[1].x) / 2;
        const midY = (pts[0].y + pts[1].y) / 2;
        const rect = viewportEl.getBoundingClientRect();
        stopCameraAnimation();
        zoomTo(zoomAroundPoint(
          camera,
          pinchState.scale * (dist / pinchState.dist),
          midX - rect.left,
          midY - rect.top,
          metrics,
          viewport,
          baseScale
        ));
        userMovedCamera = true;
        return;
      }
    }

    if (!panState || e.pointerId !== panState.pointerId) return;
    const totalMove = Math.hypot(e.clientX - panState.startX, e.clientY - panState.startY);
    if (!panState.moved && totalMove < 5) return;
    if (!panState.moved) {
      panState.moved = true;
      try {
        viewportEl?.setPointerCapture(e.pointerId);
      } catch {}
    }
    isPanning = true;
    stopCameraAnimation();
    const dx = e.clientX - panState.lastX;
    const dy = e.clientY - panState.lastY;
    panState.lastX = e.clientX;
    panState.lastY = e.clientY;
    camera = panCamera(camera, dx, dy, metrics, viewport);
    userMovedCamera = true;
  }

  function endStagePointer(e: PointerEvent) {
    if (e.pointerType === 'touch') {
      activeTouches.delete(e.pointerId);
      if (activeTouches.size < 2) pinchState = null;
    }
    if (!panState || e.pointerId !== panState.pointerId) return;
    if (panState.moved) {
      suppressClick = true;
      queueMicrotask(() => { suppressClick = false; });
    }
    try {
      if (viewportEl?.hasPointerCapture(e.pointerId)) viewportEl.releasePointerCapture(e.pointerId);
    } catch {}
    panState = null;
    isPanning = false;
  }

  function selectTopic(topicId: string | null) {
    activeTopicId = topicId;
    hoveredTopicId = null;
    if (!topicId) {
      applyFit(true);
      return;
    }
    const topic = topicById.get(topicId);
    if (!topic || viewport.width <= 0 || viewport.height <= 0) return;
    userMovedCamera = true;
    animateCameraTo(fitTopicCamera(topic.bounds, metrics, viewport, baseScale, 42), true);
  }

  function selectCell(cell: SemanticGridCell, opts?: { centerCamera?: boolean; revealIfDimmed?: boolean; keepInspector?: boolean }) {
    if (opts?.revealIfDimmed && filterState.hasFilter && !filterState.matchingIds.has(cell.item_id)) {
      if (activeTopicId && activeTopicId !== cell.topic_id) activeTopicId = null;
      if (query.trim()) query = '';
    }
    clearTimeout(hoverTimer);
    settledHoverId = null;
    selectedId = cell.item_id;
    if (!opts?.keepInspector) onFocusItem?.(cell.item);
    const baseCam = animTarget ?? camera;
    if (viewport.width > 0 && viewport.height > 0) {
      const nextCam = focusCellCamera(cell, baseCam, metrics, viewport, !!opts?.centerCamera);
      if (nextCam.tx !== baseCam.tx || nextCam.ty !== baseCam.ty) {
        userMovedCamera = true;
        animateCameraTo(nextCam, true);
      }
    }
  }

  function handleCellClick(cell: SemanticGridCell, e: MouseEvent) {
    if (suppressClick) return;
    e.stopPropagation();
    const isDimmed = filterState.hasFilter && !filterState.matchingIds.has(cell.item_id);
    selectCell(cell, { revealIfDimmed: isDimmed, centerCamera: isDimmed,
      keepInspector: inspecting && (e.type === 'contextmenu' || e.shiftKey || e.ctrlKey || e.metaKey) });
  }

  function clearSelection() {
    selectedId = null;
    hoveredRelatedId = null;
    onFocusItem?.(null);
  }

  function activateCell(cell: SemanticGridCell) {
    const item = cell.item;
    const primaryAtt = item.attachments?.[0];
    const primaryLink = item.links?.[0];
    if (primaryAtt && (primaryAtt.kind === 'image' || primaryAtt.kind === 'video')) {
      onOpenLightbox(primaryAtt, item);
      return;
    }
    if (onOpenReader && primaryLink && (primaryLink.article_markdown || primaryLink.article_text)) {
      onOpenReader(primaryLink);
      return;
    }
    onInspectItem(item, primaryAtt?.id ?? null);
  }

  function handleSelectRelated(rel: ClassifiedRelated) {
    const target = rel.targetCell ?? cellById.get(rel.item_id);
    if (!target) return;
    hoveredRelatedId = null;
    // If dimmed by active filters, smoothly clear blocking filters before centering & selecting.
    if (rel.outsideFilter) {
      if (activeTopicId && activeTopicId !== target.topic_id) activeTopicId = null;
      if (query.trim()) query = '';
    }
    selectCell(target, { centerCamera: true, revealIfDimmed: true });
  }

  function setZoomToMultiplier(targetMult: number) {
    if (viewport.width <= 0 || viewport.height <= 0 || metrics.worldWidth <= 0) return;
    if (Math.abs(targetMult - 1) < 0.05) {
      applyFit(true);
      return;
    }
    const refCam = animTarget ?? camera;
    const anchorX = selectedCell
      ? cellRect(selectedCell.col, selectedCell.row, metrics).cx * refCam.scale + refCam.tx
      : viewport.width / 2;
    const anchorY = selectedCell
      ? cellRect(selectedCell.col, selectedCell.row, metrics).cy * refCam.scale + refCam.ty
      : viewport.height / 2;
    const clampedAnchorX = Math.max(0, Math.min(viewport.width, anchorX));
    const clampedAnchorY = Math.max(0, Math.min(viewport.height, anchorY));
    const next = zoomAroundPoint(refCam, baseScale * targetMult, clampedAnchorX, clampedAnchorY, metrics, viewport, baseScale);
    userMovedCamera = true;
    animateCameraTo(selectedCell ? focusCellCamera(selectedCell, next, metrics, viewport) : next, true);
  }

  function zoomIn() {
    const mult = zoomMultiplier((animTarget ?? camera).scale, baseScale);
    const next = mult >= 2.88 ? 3.8 : stepZoomMultiplier(mult, 1);
    setZoomToMultiplier(next);
  }

  function zoomOut() {
    const mult = zoomMultiplier((animTarget ?? camera).scale, baseScale);
    const next = mult > 3.15 ? 3 : stepZoomMultiplier(mult, -1);
    setZoomToMultiplier(next);
  }

  function zoomCycle() {
    const mult = zoomMultiplier((animTarget ?? camera).scale, baseScale);
    const next = mult < 1.5 ? 2 : mult < 2.5 ? 3 : mult < 3.4 ? 3.8 : 1;
    setZoomToMultiplier(next);
  }

  function zoomReset() {
    applyFit(true);
  }

  function matchingItemsList(): Item[] {
    const out: Item[] = [];
    for (const c of cells) {
      if (!filterState.hasFilter || filterState.matchingIds.has(c.item_id)) {
        out.push(c.item);
      }
    }
    return out;
  }

  function handleClusterAddToShelf() {
    const items = matchingItemsList();
    if (items.length > 0) onAddItemsToShelf(items);
  }

  function handleClusterSelect() {
    if (!onSelectFiles) return;
    const files: Attachment[] = [];
    const posts: Item[] = [];
    for (const item of matchingItemsList()) {
      const atts = item.attachments ?? [];
      if (atts.length > 0) files.push(...atts);
      else posts.push(item);
    }
    onSelectFiles(files, posts);
  }

  async function handleReconnect() {
    if (!onReconnectStorage || reconnecting) return;
    reconnecting = true;
    try {
      await onReconnectStorage();
    } finally {
      reconnecting = false;
    }
  }

  // ---------- Exported Imperative API (Contract #362) ----------

  export function escapeLayer(): (() => void) | undefined {
    if (helpOpen) return () => { helpOpen = false; };
    if (selectedId !== null) return () => { clearSelection(); };
    if (query.trim().length > 0) return () => { query = ''; };
    if (activeTopicId !== null) return () => { selectTopic(null); };
    return undefined;
  }

  export function handleKey(e: KeyboardEvent): boolean {
    if (e.defaultPrevented || isCompositionKey(e) || isEditing(e)) return false;
    if (e.metaKey || e.ctrlKey || e.altKey) return false;

    const arrowMap: Record<string, ArrowDirection> = {
      ArrowUp: 'up',
      ArrowDown: 'down',
      ArrowLeft: 'left',
      ArrowRight: 'right'
    };

    const dir = arrowMap[e.key];
    if (dir) {
      if (!cells.length) return false;
      e.preventDefault();
      const next = findNeighborCell(
        selectedCell,
        dir,
        cells,
        filterState.hasFilter ? filterState.matchingIds : undefined
      );
      if (next) {
        selectCell(next, { centerCamera: false });
        const targetId = next.item_id;
        void tick().then(() => {
          const el = viewportEl?.querySelector<HTMLElement>(`[data-semantic-cell="${CSS.escape(targetId)}"]`);
          el?.focus({ preventScroll: true });
        });
      }
      return true;
    }

    if (e.key === '+' || e.key === '=') {
      e.preventDefault();
      zoomIn();
      return true;
    }

    if (e.key === '-' || e.key === '_') {
      e.preventDefault();
      zoomOut();
      return true;
    }

    if (e.key === '0') {
      e.preventDefault();
      zoomReset();
      return true;
    }

    if (e.key === '/') {
      e.preventDefault();
      toolbarRef?.focusSearch();
      return true;
    }

    if ((e.key === 'Enter' || e.key === 'j' || e.key === 'J') && selectedCell) {
      const target = e.target as Element | null;
      if (target?.closest('button, a[href]')) {
        return false;
      }
      e.preventDefault();
      onJumpItem(selectedCell.item);
      return true;
    }

    if (e.key === ' ' && selectedCell) {
      const target = e.target as Element | null;
      if (target?.closest('button, a[href]')) {
        return false;
      }
      e.preventDefault();
      activateCell(selectedCell);
      return true;
    }

    if (e.shiftKey && (e.key === 'S' || e.key === 's')) {
      if (selectedCell) {
        e.preventDefault();
        onAddToShelf(selectedCell.item, selectedCell.item.attachments?.[0]);
        return true;
      }
      if (activeTopicId && filterState.matchCount > 0) {
        e.preventDefault();
        handleClusterAddToShelf();
        return true;
      }
      return false;
    }

    return false;
  }

  export function selectItem(itemId: string): boolean {
    const target = cellById.get(itemId);
    if (!target) return false;
    selectCell(target, { centerCamera: true, revealIfDimmed: true });
    return true;
  }

  export function visibleMedia(): { att: Attachment; item: Item }[] {
    const ordered = [...cells].sort((a, b) => a.row - b.row || a.col - b.col);
    const pool = filterState.hasFilter && filterState.matchCount > 0
      ? ordered.filter((c) => filterState.matchingIds.has(c.item_id))
      : ordered;
    const out: { att: Attachment; item: Item }[] = [];
    for (const c of pool) {
      for (const att of c.item.attachments ?? []) {
        if (att.kind === 'image' || att.kind === 'video') {
          out.push({ att, item: c.item });
        }
      }
    }
    return out;
  }

  export function count(): number {
    return data?.item_count ?? cells.length;
  }
</script>

<section
  bind:this={rootEl}
  class="sg-root"
  data-wzyrm-part="semantic-grid"
  aria-label="Semantic Grid map"
>
  {#if !quietMode && !unsupported && !error && (cells.length > 0 || loading)}
    <SemanticGridToolbar
      bind:this={toolbarRef}
      {topics}
      totalCount={cells.length}
      {activeTopicId}
      {hoveredTopicId}
      {query}
      topicMatchCounts={filterState.topicMatchCounts}
      matchCount={filterState.matchCount}
      {mode}
      colorCapable={Boolean(data?.color_capable)}
      {themeKey}
      {palette}
      zoomMultiplier={currentZoomMult}
      {canZoomOut}
      {canZoomIn}
      {isResettable}
      onSelectTopic={selectTopic}
      onHoverTopic={(id) => { hoveredTopicId = id; }}
      onQueryChange={(next) => { query = next; }}
      {onModeChange}
      onZoomOut={zoomOut}
      onZoomIn={zoomIn}
      onZoomCycle={zoomCycle}
      onZoomReset={zoomReset}
      onClusterAddToShelf={handleClusterAddToShelf}
      onClusterSelect={handleClusterSelect}
    />
  {/if}

  {#if !storageAvailable}
    <div class="sg-storage-banner" role="status">
      <Icon name="hard-drive" size={14} />
      <span>
        {storageVolumeLabel ? `${storageVolumeLabel} is offline` : 'Storage volume offline'} — some media thumbnails may be unavailable.
      </span>
      {#if onReconnectStorage}
        <button type="button" disabled={reconnecting} onclick={handleReconnect}>
          {reconnecting ? 'Reconnecting…' : 'Reconnect'}
        </button>
      {/if}
    </div>
  {/if}

  <div class="sg-stage">
    {#if unsupported}
      <div class="sg-empty-state">
        <div class="sg-empty-icon"><Icon name="layers" size={18} /></div>
        <h3 class="sg-empty-title">Semantic map needs a newer hub</h3>
        <p class="sg-empty-copy">
          This library hub does not expose the local semantic map endpoint yet. Update wzyrmd or browse in Grid view.
        </p>
        {#if onSwitchToGrid}
          <button type="button" class="sg-primary-btn" onclick={onSwitchToGrid}>
            <Icon name="grid" size={14} />
            <span>Switch to Grid</span>
          </button>
        {/if}
      </div>
    {:else if error && cells.length === 0}
      <div class="sg-empty-state">
        <div class="sg-empty-icon"><Icon name="alert-circle" size={18} /></div>
        <h3 class="sg-empty-title">Could not build semantic map</h3>
        <p class="sg-empty-copy">{error}</p>
        <div class="sg-empty-actions">
          {#if onRetry}
            <button type="button" class="sg-primary-btn" onclick={onRetry}>
              <Icon name="refresh" size={14} />
              <span>Retry</span>
            </button>
          {/if}
          {#if onSwitchToGrid}
            <button type="button" class="sg-ghost-btn" onclick={onSwitchToGrid}>
              <span>Switch to Grid</span>
            </button>
          {/if}
        </div>
      </div>
    {:else if loading && cells.length === 0}
      <div class="sg-empty-state wzyrm-loading-delayed" role="status" aria-live="polite">
        <div class="sg-loading-grid" aria-hidden="true">
          {#each Array(12) as _}
            <span></span>
          {/each}
        </div>
        <p class="sg-empty-copy">Mapping semantic territories…</p>
      </div>
    {:else if cells.length === 0}
      <div class="sg-empty-state">
        <div class="sg-empty-icon"><Icon name="inbox" size={18} /></div>
        <h3 class="sg-empty-title">Nothing to map yet</h3>
        <p class="sg-empty-copy">
          Drop notes, screenshots, audio clips, or links here and wzyrm will organize them into navigable semantic territories locally.
        </p>
      </div>
    {:else}
      <!-- Interactive GPU-composited map viewport -->
      <div
        bind:this={viewportEl}
        class="sg-viewport"
        class:panning={isPanning}
        class:can-pan={!directDragEnabled}
        role="grid"
        aria-label="Semantic map canvas"
        tabindex="-1"
        onpointerdown={onStagePointerDown}
        onpointermove={onStagePointerMove}
        onpointerup={endStagePointer}
        onpointercancel={endStagePointer}
        onpointerleave={() => { if (panState && !panState.moved) panState = null; }}
        onkeydown={(e) => { handleKey(e); }}
        onclick={(e) => {
          if (suppressClick) return;
          if (!(e.target as Element | null)?.closest('[data-semantic-cell]')) {
            if (selectedId) clearSelection();
          }
        }}
        ondblclick={(e) => {
          if ((e.target as Element | null)?.closest('[data-semantic-cell]')) return;
          if (currentZoomMult > 1.25) zoomReset();
          else setZoomToMultiplier(2);
        }}
      >
        <div
          class="sg-world"
          class:panning={isPanning}
          style:width={`${worldW}px`}
          style:height={`${worldH}px`}
          style:transform={`translate3d(${Math.round(camera.tx)}px, ${Math.round(camera.ty)}px, 0) scale(${camera.scale / camScale})`}
        >
          <!-- Layer 1: Inset Zero-Overlap Territory Contours (Crisp Screen-Space SVG) -->
          <svg
            class="sg-svg-layer sg-territories"
            width={worldW}
            height={worldH}
            viewBox={`0 0 ${worldW} ${worldH}`}
            aria-hidden="true"
          >
            {#each topics as topic (topic.id)}
              {@const contour = territory.contours.get(topic.id)}
              {@const token = getTopicColorToken(topic.color_slot, palette, topic.dominant_color, preferDominant)}
              {@const isActive = activeTopicId === topic.id}
              {@const isHovered = hoveredTopicId === topic.id}
              {@const isDimmedTopic = activeTopicId !== null && !isActive}
              {#if contour && contour.paths.length > 0}
                <path
                  d={contour.paths.join(' ')}
                  fill={token.territoryFill}
                  fill-rule="evenodd"
                  fill-opacity={isDimmedTopic ? 0.14 : isActive || isHovered ? 0.95 : 0.72}
                  stroke={isActive || isHovered ? token.contourActive : token.contour}
                  stroke-opacity={isDimmedTopic ? 0.18 : isActive || isHovered ? 0.95 : 0.62}
                  stroke-width={isActive || isHovered ? 1.75 : 1.15}
                  stroke-linejoin="round"
                  data-wzyrm-part="semantic-territory"
                  class="sg-territory-path"
                />
              {/if}
            {/each}
          </svg>

          <div class="sg-cells-layer">
            {#each visibleCells as cell (cell.item_id)}
              {@const topic = topicById.get(cell.topic_id)}
              {@const token = getTopicColorToken(
                topic?.color_slot ?? 0,
                palette,
                cell.dominant_color ?? topic?.dominant_color,
                preferDominant
              )}
              {@const box = scaledCellRect(cell.col, cell.row, metrics, camScale)}
              {@const isDimmed = filterState.hasFilter && !filterState.matchingIds.has(cell.item_id)}
              {@const isSelected = selectedId === cell.item_id}
              {@const isMultiSelected = selectedIds.has(cell.item_id) || Boolean(cell.item.attachments?.some((a) => selectedIds.has(a.id)))}
              <SemanticGridCellView
                {cell}
                {box}
                {token}
                {lod}
                selected={isSelected}
                dimmed={isDimmed}
                multiSelected={isMultiSelected}
                affinityScore={affinityScores.get(cell.item_id) ?? 0}
                {directDragEnabled}
                {selectedAttachments}
                {selectedPosts}
                onSelect={handleCellClick}
                onActivate={activateCell}
                onJump={(c) => onJumpItem(c.item)}
                onHover={handleCellHover}
                {onItemContextMenu}
                {onDragError}
              />
            {/each}
          </div>

          {#if affinityArcs.length > 0}
            <svg
              class="sg-svg-layer sg-affinity-layer"
              width={worldW}
              height={worldH}
              viewBox={`0 0 ${worldW} ${worldH}`}
              aria-hidden="true"
            >
              {#each affinityArcs as arc (arc.sourceId + ':' + arc.targetId)}
                {@const targetTopic = topicById.get(arc.targetTopicId)}
                {@const tok = getTopicColorToken(
                  targetTopic?.color_slot ?? 0,
                  palette,
                  targetTopic?.dominant_color,
                  preferDominant
                )}
                {@const emphasized = hoveredRelatedId === arc.targetId}
                {@const mutedByHover = hoveredRelatedId !== null && !emphasized}
                {@const baseOpacity = emphasized ? 0.96 : mutedByHover ? 0.16 : arc.outsideFilter ? 0.45 : 0.44 + arc.score * 0.44}
                <path
                  d={arc.path}
                  fill="none"
                  stroke="var(--sg-canvas, var(--bg-canvas))"
                  stroke-width={emphasized ? 4.4 : 3.2}
                  stroke-opacity={mutedByHover ? 0.14 : 0.72}
                  stroke-linecap="round"
                />
                <path
                  d={arc.path}
                  fill="none"
                  stroke={tok.affinityStroke}
                  stroke-width={emphasized ? 2.2 : 1.5}
                  stroke-opacity={baseOpacity}
                  stroke-dasharray={arc.outsideFilter ? '4 4' : 'none'}
                  stroke-linecap="round"
                  data-wzyrm-part="semantic-edge"
                />
                <circle
                  cx={arc.x2}
                  cy={arc.y2}
                  r={emphasized ? 4.4 : 3.2}
                  fill={tok.swatch}
                  fill-opacity={mutedByHover ? 0.25 : emphasized ? 1 : 0.9}
                  stroke="var(--sg-canvas, var(--bg-canvas))"
                  stroke-width="1.4"
                />
              {/each}
            </svg>
          {/if}

          <!-- Layer 4: Quiet Floating 1x Island Labels (only in 1x overview with no topic filter or active selection) -->
          {#if activeTopicId === null && !selectedCell && lod === 1 && labelOpacity > 0.02 && islandLabels.length > 0}
            <div
              class="sg-labels-layer"
              style:opacity={labelOpacity}
              aria-hidden="true"
            >
              {#each islandLabels as lbl (lbl.topicId)}
                {@const token = getTopicColorToken(lbl.colorSlot, palette, lbl.dominantColor, preferDominant)}
                <div
                  class="sg-island-label"
                  style:left={`${lbl.x}px`}
                  style:top={`${lbl.y}px`}
                  style:max-width={`${lbl.maxWidth}px`}
                  style:transform="translate(-50%, -50%)"
                >
                  <span class="sg-island-dot" style:background={token.swatch}></span>
                  <span class="sg-island-name">{lbl.label}</span>
                </div>
              {/each}
            </div>
          {/if}
        </div>

        {#if filterState.hasFilter && filterState.matchCount === 0}
          <div class="sg-no-match-pill" role="status">
            <span>No matching cells in this map</span>
            <button
              type="button"
              onclick={() => { query = ''; activeTopicId = null; applyFit(true); }}
            >
              Clear filter
            </button>
          </div>
        {/if}

        {#if loading}
          <div class="sg-refresh-pill" role="status">
            <Icon name="refresh" size={12} class="wzyrm-spin" />
            <span>Updating map…</span>
          </div>
        {/if}
      </div>

      <!-- Collapsible Right Detail Card (opens only when a cell is selected; hidden in Quiet Mode) -->
      {#if selectedCell && !quietMode}
        {@const detailToken = getTopicColorToken(
          selectedTopic?.color_slot ?? 0,
          palette,
          selectedCell.dominant_color ?? selectedTopic?.dominant_color,
          preferDominant
        )}
        <SemanticGridDetail
          cell={selectedCell}
          topic={selectedTopic}
          token={detailToken}
          related={relatedItems}
          {mode}
          {themeKey}
          {palette}
          onClose={clearSelection}
          onSelectTopic={(tid) => selectTopic(activeTopicId === tid ? null : tid)}
          onSelectRelated={handleSelectRelated}
          onHoverRelated={(id) => { hoveredRelatedId = id; }}
          {onOpenLightbox}
          {onOpenReader}
          {onInspectItem}
          {onJumpItem}
          {onJumpChannel}
          {onClickTag}
          {onAddToShelf}
          {onDownloadAttachment}
          {onAttachmentContextMenu}
          {onDragError}
        />
      {/if}
    {/if}
  </div>

  <!-- Compact Calm Bottom Legend Strip -->
  {#if !quietMode && !unsupported && !error && cells.length > 0}
    <footer class="sg-footer" data-wzyrm-part="semantic-grid-footer">
      <div class="sg-footer-count font-mono-meta">
        {#if filterState.hasFilter}
          <span>{filterState.matchCount} of {cells.length} items</span>
        {:else}
          <span>{cells.length} {cells.length === 1 ? 'item' : 'items'}</span>
          {#if topics.length > 1}
            <span class="sg-footer-sep" aria-hidden="true">·</span>
            <span>{topics.length} clusters</span>
          {/if}
        {/if}
        {#if data?.truncated && data.total_items > cells.length}
          <span class="sg-footer-sep" aria-hidden="true">·</span>
          <span>of {data.total_items}</span>
        {/if}
      </div>

      <div class="sg-footer-summary">
        {#if footerTopic}
          <strong class="sg-footer-topic">{footerTopic.label}.</strong>
          {#if footerTopic.summary}
            <span class="sg-footer-desc">{footerTopic.summary}</span>
          {/if}
          {#if footerTopic.terms?.length}
            <span class="sg-footer-terms font-mono-meta">
              {#each footerTopic.terms.slice(0, 4) as term}
                <span>{term}</span>
              {/each}
            </span>
          {/if}
        {:else if data?.method}
          <span class="sg-footer-desc">
            {mode === 'color' ? 'Grouped locally by perceptual color palette.' : 'Grouped locally by meaning, tags, and media similarity.'}
          </span>
        {/if}
      </div>

      <div class="sg-help-anchor">
        <button
          type="button"
          class="sg-help-btn"
          aria-expanded={helpOpen}
          onclick={() => { helpOpen = !helpOpen; }}
        >
          <Icon name={helpOpen ? 'chevron-down' : 'chevron-right'} size={12} />
          <span>How the map works</span>
        </button>

        {#if helpOpen}
          <div class="sg-help-popover menu-surface" role="dialog" aria-label="How the semantic map works">
            <div class="sg-help-head">
              <strong>Local Semantic Grid</strong>
              <button type="button" aria-label="Close" onclick={() => { helpOpen = false; }}>
                <Icon name="x" size={12} />
              </button>
            </div>
            <p>
              Items are clustered and laid out 100% locally on your hub using text, tags, links, audio, and visual color signals. Adjacent cells are semantically closer, and territory contours mark cluster boundaries.
            </p>
            <dl class="sg-help-keys font-mono-meta">
              <div><dt>Arrows</dt><dd>Walk 2D neighbors</dd></div>
              <div><dt>+ / - / 0</dt><dd>Zoom &amp; fit map</dd></div>
              <div><dt>/</dt><dd>Filter map</dd></div>
              <div><dt>Enter / J</dt><dd>Jump to post</dd></div>
              <div><dt>Space</dt><dd>Preview item</dd></div>
              <div><dt>Shift+S</dt><dd>Keep on Shelf</dd></div>
              <div><dt>Esc</dt><dd>Close detail or clear filter</dd></div>
            </dl>
          </div>
        {/if}
      </div>
    </footer>
  {/if}
</section>

<style>
  .sg-root {
    container-type: inline-size;
    container-name: semantic-grid;
    display: flex;
    flex-direction: column;
    width: 100%;
    height: 100%;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
    background: var(--sg-canvas, var(--bg-canvas));
    color: var(--sg-ink, var(--ink-primary));
    position: relative;
  }

  .sg-storage-banner {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 14px;
    background: var(--status-warn-soft);
    color: var(--status-warn-ink);
    border-bottom: 1px solid var(--border-hairline);
    font-size: 12px;
    flex: none;
  }
  .sg-storage-banner button {
    margin-left: auto;
    height: 22px;
    padding: 0 8px;
    border-radius: var(--radius-control);
    border: 1px solid var(--border-subtle);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 11.5px;
    font-weight: 500;
    cursor: pointer;
  }

  .sg-stage {
    position: relative;
    flex: 1 1 auto;
    min-width: 0;
    min-height: 0;
    display: flex;
    overflow: clip;
  }

  .sg-viewport {
    position: relative;
    flex: 1 1 auto;
    min-width: 0;
    min-height: 0;
    overflow: clip;
    contain: strict;
    background: var(--sg-canvas, var(--bg-canvas));
    touch-action: none;
    user-select: none;
  }
  .sg-viewport:focus,
  .sg-viewport:focus-visible {
    outline: none !important;
    outline-offset: 0 !important;
  }
  .sg-viewport.can-pan {
    cursor: grab;
  }
  .sg-viewport.panning {
    cursor: grabbing;
  }

  .sg-world {
    position: absolute;
    left: 0;
    top: 0;
    transform-origin: 0 0;
    contain: layout style size;
  }
  .sg-world.panning {
    will-change: transform;
  }

  .sg-svg-layer {
    position: absolute;
    left: 0;
    top: 0;
    pointer-events: none;
    overflow: visible;
  }
  .sg-territories {
    z-index: 1;
  }
  .sg-territory-path {
    transition: fill-opacity 130ms ease, stroke-opacity 130ms ease, stroke-width 130ms ease;
  }

  .sg-cells-layer {
    position: absolute;
    inset: 0;
    z-index: 3;
  }

  .sg-affinity-layer {
    z-index: 2;
  }

  .sg-labels-layer {
    position: absolute;
    inset: 0;
    z-index: 9;
    pointer-events: none;
    transition: opacity 130ms ease;
  }

  .sg-island-label {
    position: absolute;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 3px 8px;
    border-radius: 999px;
    background: color-mix(in srgb, var(--bg-elevated) 86%, transparent);
    border: 1px solid var(--border-subtle);
    box-shadow: var(--shadow-toolbar);
    color: var(--ink-primary);
    font-size: 11px;
    font-weight: 600;
    letter-spacing: -0.01em;
    white-space: nowrap;
    pointer-events: none;
  }
  .sg-island-dot {
    width: 6px;
    height: 6px;
    border-radius: 2px;
    flex: none;
  }
  .sg-island-name {
    min-width: 0;
    max-width: 140px;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .sg-no-match-pill,
  .sg-refresh-pill {
    position: absolute;
    left: 50%;
    transform: translateX(-50%);
    display: inline-flex;
    align-items: center;
    gap: 8px;
    padding: 6px 12px;
    border-radius: 999px;
    background: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
    box-shadow: var(--shadow-toolbar);
    color: var(--ink-secondary);
    font-size: 12px;
    z-index: 15;
  }
  .sg-no-match-pill {
    bottom: 16px;
  }
  .sg-no-match-pill button {
    color: var(--accent);
    font-weight: 500;
    cursor: pointer;
  }
  .sg-no-match-pill button:hover {
    text-decoration: underline;
    text-underline-offset: 2px;
  }
  .sg-refresh-pill {
    top: 12px;
    padding: 4px 10px;
    font-size: 11.5px;
  }

  /* Calm Empty / Loading / Error / Legacy Hub States */
  .sg-empty-state {
    flex: 1 1 auto;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    text-align: center;
    padding: 24px;
    gap: 8px;
    max-width: 380px;
    margin: auto;
  }
  .sg-empty-icon {
    width: 40px;
    height: 40px;
    border-radius: 10px;
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    color: var(--ink-muted);
    display: grid;
    place-items: center;
    margin-bottom: 4px;
  }
  .sg-empty-title {
    margin: 0;
    font-size: 15px;
    font-weight: 600;
    letter-spacing: -0.015em;
    color: var(--ink-primary);
  }
  .sg-empty-copy {
    margin: 0;
    font-size: 12.5px;
    line-height: 1.5;
    color: var(--ink-muted);
  }
  .sg-empty-actions {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 6px;
  }
  .sg-primary-btn,
  .sg-ghost-btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 30px;
    padding: 0 12px;
    border-radius: var(--radius-control);
    font-size: 12.5px;
    font-weight: 500;
    cursor: pointer;
  }
  .sg-primary-btn {
    background: var(--action-primary-bg);
    color: var(--action-primary-ink);
  }
  .sg-primary-btn:hover {
    background: var(--action-primary-hover);
  }
  .sg-ghost-btn {
    border: 1px solid var(--border-subtle);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
  }
  .sg-ghost-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .sg-loading-grid {
    display: grid;
    grid-template-columns: repeat(4, 34px);
    gap: 5px;
    margin-bottom: 8px;
  }
  .sg-loading-grid span {
    height: 24px;
    border-radius: 4px;
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
  }

  /* Bottom Legend Strip */
  .sg-footer {
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 30px;
    padding: 4px 14px;
    background: var(--bg-canvas);
    border-top: 1px solid var(--border-hairline);
    font-size: 11.5px;
    color: var(--ink-muted);
    flex: none;
    min-width: 0;
    position: relative;
    z-index: 18;
  }

  .sg-footer-count {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    white-space: nowrap;
    flex: none;
    font-variant-numeric: tabular-nums;
  }
  .sg-footer-sep {
    opacity: 0.45;
  }

  .sg-footer-summary {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    flex: 1 1 auto;
    overflow: hidden;
  }
  .sg-footer-topic {
    font-weight: 600;
    color: var(--ink-primary);
    white-space: nowrap;
    flex: none;
  }
  .sg-footer-desc {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
    color: var(--ink-secondary);
  }
  .sg-footer-terms {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex: none;
  }
  .sg-footer-terms span {
    padding: 0 5px;
    border-radius: 3px;
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    color: var(--ink-muted);
    font-size: 10px;
    line-height: 17px;
  }

  .sg-help-anchor {
    position: relative;
    flex: none;
    margin-left: auto;
  }
  .sg-help-btn {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 22px;
    padding: 0 6px;
    border-radius: var(--radius-control);
    color: var(--ink-muted);
    font-size: 11.5px;
    white-space: nowrap;
    cursor: pointer;
  }
  .sg-help-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .sg-help-popover {
    position: absolute;
    right: 0;
    bottom: calc(100% + 8px);
    width: min(320px, calc(100cqw - 24px));
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 8px;
    color: var(--ink-primary);
    z-index: 30;
  }
  .sg-help-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 12.5px;
  }
  .sg-help-head button {
    display: grid;
    place-items: center;
    width: 20px;
    height: 20px;
    border-radius: 4px;
    color: var(--ink-muted);
    cursor: pointer;
  }
  .sg-help-head button:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }
  .sg-help-popover p {
    margin: 0;
    font-size: 12px;
    line-height: 1.48;
    color: var(--ink-secondary);
  }
  .sg-help-keys {
    margin: 2px 0 0;
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 5px 10px;
    font-size: 10.5px;
    padding-top: 8px;
    border-top: 1px solid var(--border-hairline);
  }
  .sg-help-keys div {
    display: flex;
    align-items: baseline;
    gap: 6px;
  }
  .sg-help-keys dt {
    padding: 0 4px;
    border-radius: 3px;
    background: var(--bg-subtle);
    border: 1px solid var(--border-subtle);
    color: var(--ink-primary);
    white-space: nowrap;
  }
  .sg-help-keys dd {
    margin: 0;
    color: var(--ink-muted);
    font-family: var(--font-sans);
  }

  @container semantic-grid (width < 760px) {
    .sg-footer-terms {
      display: none;
    }
  }
  @container semantic-grid (width < 520px) {
    .sg-footer {
      padding-inline: 10px;
    }
    .sg-footer-summary {
      display: none;
    }
  }
</style>
