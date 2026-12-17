package io.kotocore.surface

import android.content.Context
import android.content.Intent
import android.graphics.PixelFormat
import android.net.Uri
import android.os.Build
import android.provider.Settings
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.view.WindowManager

/**
 * Unstyled, theme-free floating window host for uninterrupted Android meetings.
 *
 * Responsibilities (strictly headless mechanics — ZERO colors, fonts, or UI):
 * - SYSTEM_ALERT_WINDOW permission check + settings intent helper
 * - Non-focusable WindowManager attachment (never steals keyboard/touch from host apps)
 * - Smooth drag positioning with optional screen-edge clamping
 * - Safe idempotent attach/detach lifecycle cleanup
 *
 * Host apps provide their own native View / ComposeView / custom layout.
 */
class FloatingWindowHost(private val context: Context) {
    data class Position(val x: Int, val y: Int)

    private val wm = context.getSystemService(Context.WINDOW_SERVICE) as WindowManager
    private var attachedView: View? = null
    private var layoutParams: WindowManager.LayoutParams? = null

    fun canDrawOverlays(): Boolean = Settings.canDrawOverlays(context)

    fun overlaySettingsIntent(): Intent = Intent(
        Settings.ACTION_MANAGE_OVERLAY_PERMISSION,
        Uri.parse("package:${context.packageName}")
    ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)

    val isAttached: Boolean get() = attachedView != null

    /**
     * Attaches [contentView] as a floating overlay at [initial].
     * Returns false when overlay permission is missing.
     */
    fun attach(
        contentView: View,
        initial: Position = Position(x = 24, y = 160),
        draggable: Boolean = true,
        snapToEdge: Boolean = false,
        edgeMarginPx: Int = 12,
        onMoved: ((Position) -> Unit)? = null,
    ): Boolean {
        if (!canDrawOverlays()) return false
        detach()
        val windowType = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY
        } else {
            @Suppress("DEPRECATION")
            WindowManager.LayoutParams.TYPE_PHONE
        }
        val params = WindowManager.LayoutParams(
            WindowManager.LayoutParams.WRAP_CONTENT,
            WindowManager.LayoutParams.WRAP_CONTENT,
            windowType,
            WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or
                WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN,
            PixelFormat.TRANSLUCENT
        ).apply {
            gravity = Gravity.TOP or Gravity.START
            x = initial.x
            y = initial.y
        }
        if (draggable) {
            attachDragListener(contentView, params, snapToEdge, edgeMarginPx, onMoved)
        }
        wm.addView(contentView, params)
        attachedView = contentView
        layoutParams = params
        return true
    }

    fun moveTo(position: Position) {
        val view = attachedView ?: return
        val params = layoutParams ?: return
        params.x = position.x
        params.y = position.y
        try {
            wm.updateViewLayout(view, params)
        } catch (_: IllegalArgumentException) {
            // View already detached by window manager.
        }
    }

    fun detach() {
        val view = attachedView ?: return
        attachedView = null
        layoutParams = null
        try {
            wm.removeViewImmediate(view)
        } catch (_: IllegalArgumentException) {
            // Already removed.
        }
    }

    private fun screenSize(): FloatingWindowGeometry.RectSize {
        val dm = context.resources.displayMetrics
        return FloatingWindowGeometry.RectSize(width = dm.widthPixels, height = dm.heightPixels)
    }

    private fun attachDragListener(
        view: View,
        params: WindowManager.LayoutParams,
        snapToEdge: Boolean,
        edgeMarginPx: Int,
        onMoved: ((Position) -> Unit)?,
    ) {
        var downX = 0f
        var downY = 0f
        var startX = 0
        var startY = 0
        var moved = false
        view.setOnTouchListener { v, event ->
            val winSize = FloatingWindowGeometry.RectSize(v.width.coerceAtLeast(1), v.height.coerceAtLeast(1))
            val screen = screenSize()
            when (event.actionMasked) {
                MotionEvent.ACTION_DOWN -> {
                    downX = event.rawX
                    downY = event.rawY
                    startX = params.x
                    startY = params.y
                    moved = false
                    false
                }
                MotionEvent.ACTION_MOVE -> {
                    val dx = (event.rawX - downX).toInt()
                    val dy = (event.rawY - downY).toInt()
                    if (FloatingWindowGeometry.shouldStartDrag(dx, dy)) moved = true
                    if (moved) {
                        val clamped = FloatingWindowGeometry.clamp(
                            pos = FloatingWindowGeometry.Point(startX + dx, startY + dy),
                            window = winSize,
                            screen = screen,
                            marginPx = edgeMarginPx,
                        )
                        moveTo(Position(clamped.x, clamped.y))
                        true
                    } else {
                        false
                    }
                }
                MotionEvent.ACTION_UP -> {
                    if (moved) {
                        val finalPt = if (snapToEdge) {
                            FloatingWindowGeometry.snapToHorizontalEdge(
                                pos = FloatingWindowGeometry.Point(params.x, params.y),
                                window = winSize,
                                screen = screen,
                                marginPx = edgeMarginPx,
                            )
                        } else {
                            FloatingWindowGeometry.Point(params.x, params.y)
                        }
                        if (snapToEdge) moveTo(Position(finalPt.x, finalPt.y))
                        onMoved?.invoke(Position(finalPt.x, finalPt.y))
                        true
                    } else {
                        v.performClick()
                        false
                    }
                }
                else -> false
            }
        }
    }
}
