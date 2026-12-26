package io.wzyrm.android

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class RefreshGestureTest {
    private val gesture = RefreshGesture(12f)

    @Test fun horizontalSwipesNeverTurnIntoRefresh() {
        for (dx in listOf(-14f, 14f)) {
            gesture.start(80f, 140f)
            assertFalse(gesture.canRefresh(82f, 150f))
            assertFalse(gesture.canRefresh(80f + dx, 152f))
            assertFalse(gesture.canRefresh(80f, 260f))
        }
    }

    @Test fun onlyDownwardScrollCanStartRefresh() {
        gesture.start(10f, 20f)
        assertFalse(gesture.canRefresh(10f, 5f))
        assertFalse(gesture.canRefresh(10f, 90f))
        gesture.start(10f, 20f)
        assertTrue(gesture.canRefresh(22f, 32f))
        assertTrue(gesture.canRefresh(50f, 45f))
    }

    @Test fun pinchStaysWithWebViewUntilNextPress() {
        gesture.start(50f, 50f)
        gesture.cancel()
        assertFalse(gesture.canRefresh(50f, 95f))
        gesture.start(50f, 50f)
        assertTrue(gesture.canRefresh(50f, 95f))
    }
}
