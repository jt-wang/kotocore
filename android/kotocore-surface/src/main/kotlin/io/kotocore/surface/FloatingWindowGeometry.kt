package io.kotocore.surface

import kotlin.math.abs

/**
 * Pure-Kotlin, framework-free floating window geometry helpers (screen clamping,
 * horizontal edge snapping, keyboard inset avoidance, and drag-threshold check).
 * Zero Android framework imports so host apps can unit-test layout math on JVM.
 */
object FloatingWindowGeometry {
    data class RectSize(val width: Int, val height: Int)
    data class Point(val x: Int, val y: Int)

    fun shouldStartDrag(dx: Int, dy: Int, thresholdPx: Int = 6): Boolean =
        abs(dx) > thresholdPx || abs(dy) > thresholdPx

    /**
     * Clamps [pos] so a floating window of [window] stays within [screen] minus
     * [marginPx] and above an optional soft keyboard [keyboardInsetPx].
     */
    fun clamp(
        pos: Point,
        window: RectSize,
        screen: RectSize,
        marginPx: Int = 12,
        keyboardInsetPx: Int = 0,
    ): Point {
        val maxX = (screen.width - window.width - marginPx).coerceAtLeast(marginPx)
        val usableHeight = (screen.height - keyboardInsetPx).coerceAtLeast(window.height + marginPx * 2)
        val maxY = (usableHeight - window.height - marginPx).coerceAtLeast(marginPx)
        return Point(
            x = pos.x.coerceIn(marginPx, maxX),
            y = pos.y.coerceIn(marginPx, maxY),
        )
    }

    /**
     * Snaps [pos] horizontally to the nearest left or right screen edge while
     * preserving clamped vertical position.
     */
    fun snapToHorizontalEdge(
        pos: Point,
        window: RectSize,
        screen: RectSize,
        marginPx: Int = 12,
        keyboardInsetPx: Int = 0,
    ): Point {
        val clamped = clamp(pos, window, screen, marginPx, keyboardInsetPx)
        val centerX = clamped.x + window.width / 2
        val snapX = if (centerX < screen.width / 2) {
            marginPx
        } else {
            (screen.width - window.width - marginPx).coerceAtLeast(marginPx)
        }
        return Point(x = snapX, y = clamped.y)
    }
}
