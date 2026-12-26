package io.wzyrm.android

import android.content.Context
import android.util.AttributeSet
import android.view.MotionEvent
import android.view.ViewConfiguration
import androidx.swiperefreshlayout.widget.SwipeRefreshLayout
import kotlin.math.abs

class WebRefreshLayout(context: Context, attrs: AttributeSet) : SwipeRefreshLayout(context, attrs) {
    private val gesture = RefreshGesture(maxOf(ViewConfiguration.get(context).scaledTouchSlop.toFloat(),
        12f * resources.displayMetrics.density))

    override fun onInterceptTouchEvent(event: MotionEvent): Boolean {
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> gesture.start(event.x, event.y)
            MotionEvent.ACTION_POINTER_DOWN -> gesture.cancel()
            MotionEvent.ACTION_MOVE -> if (!gesture.canRefresh(event.x, event.y)) return false
        }
        return super.onInterceptTouchEvent(event)
    }
}

// SwipeRefreshLayout normally only measures Y. Lock to the first intentional direction.
internal class RefreshGesture(private val slop: Float) {
    private var x = 0f
    private var y = 0f
    private var pull: Boolean? = null

    fun start(x: Float, y: Float) {
        this.x = x
        this.y = y
        pull = null
    }

    fun cancel() {
        pull = false
    }

    fun canRefresh(x: Float, y: Float): Boolean {
        pull?.let { return it }
        val dx = abs(x - this.x)
        val dy = y - this.y
        if (maxOf(dx, abs(dy)) < slop) return false
        return (dy >= dx).also { pull = it }
    }
}
