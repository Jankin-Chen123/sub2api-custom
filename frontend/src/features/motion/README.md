# 用户端共用动效

入口为 `@/features/motion`。应用已在 `main.ts` 加载一次 `motion.css`。新用户页面沿用 `AppLayout` 后，侧栏、按钮按压、表单聚焦、开关、表格行、Select、日期选择、BaseDialog 和 Toast 会使用共用反馈。

## 按场景选用

| 场景 | 用法 | 现有示例 |
| --- | --- | --- |
| 分批入场 | 给网格加 `motion-stagger`，前四项依次进入，其余一起进入 | 使用记录、仪表盘 |
| 跟随指针的亮色 | 在用户端统计卡加 `v-motion-spot`，保留卡片的 `::before` | UsageStatsCards |
| 分布图与表格联动 | 在三个分布图上启用 `interactive`，表格和图表共用同一份排序后的数据 | 使用记录 |
| 可点击卡片 | 在卡片上加 `motion-lift`，悬停浮起 | 渠道状态、订阅套餐 |
| 缩略图 | 在裁切容器上加 `motion-zoom`，图片作为直接子元素 | 作品库、个人头像 |
| 站外壳独立操作 | 可点击元素加 `motion-press` | 联系我们 |
| 选项 | 按钮加 `motion-choice` 和 `:aria-pressed`，文字放进 `span.motion-mark` | 充值金额、支付方式 |
| 切换内容 | 切换时更新元素的 `:key`，用 `motion-appear` 轻移淡入 | 生图预览 |
| 成功图标 | 用 `v-if` 挂载带 `motion-pop` 的对勾 | API 密钥、邀请返利 |
| 浮层 | 用 `<Transition name="motion-menu">`，按触发点设置 `transform-origin` | 作品菜单 |
| 大图预览 | 用 `motion-dialog` 过渡和 `v-motion-dialog` 原生对话框，面板加 `data-motion-panel` | ImageWorkbenchArtworkPreviewModal |
| 图表更新 | 把 `useChartMotion().value` 作为 Chart.js 的 `animation` 选项 | 用量趋势、模型占比 |

## 滑动选中

```vue
<script setup lang="ts">
import { ref } from 'vue'
import { vMotionTrack } from '@/features/motion'

const ranges = ['7d', '15d', '30d']
const active = ref(ranges[0])
</script>

<template>
  <div v-motion-track="active" class="tabs" role="group">
    <button
      v-for="range in ranges"
      :key="range"
      class="tab"
      type="button"
      :class="{ 'tab-active': active === range }"
      :aria-pressed="active === range"
      @click="active = range"
    >{{ range }}</button>
  </div>
</template>
```

按钮使用稳定的 key，选中项保留 `tab-active` 类。指令只移动底色，连续操作可以直接切换。侧栏在路由间重新挂载时使用 `v-motion-track:sidebar="router"`。

## 成功反馈和数字

```ts
import { computed } from 'vue'
import { useChartMotion, useMotionFeedback, useMotionNumber } from '@/features/motion'

const { active: copiedId, flash } = useMotionFeedback<number>(1200)
async function copy(id: number, text: string) {
  if (await copyToClipboard(text)) flash(id)
}

// 第二个参数为 true 时，首次挂载也从零开始计数。
const displayedTokens = useMotionNumber(computed(() => props.totalTokens), true)
const animation = useChartMotion()
const chartOptions = computed(() => ({ animation: animation.value }))
```

复制操作沿用页面已有的 `copyToClipboard`，用 `copiedId === row.id` 控制图标。重复操作会重新计时，页面卸载时清理定时器。数字过渡只用于展示统计值，计费、余额和提交参数直接读取原始数据。

## 维护

按压 75 ms，轻反馈 150 ms，菜单和选中底色 280 ms，卡片入场 440 ms，图表 480 ms，普通数字更新 360 ms，开启入场计数后为 640 ms。CSS 使用 `--motion-press`、`--motion-fast`、`--motion-move`、`--motion-out`、`--motion-spring`。悬停位移仅对支持悬停的精细指针启用。新增效果需兼容系统减少动态效果设置，关闭动效时仍显示最终状态。

用户端外壳通过 `playButtonFeedback` 统一响应按钮点击，快速单击和键盘激活都能看到回弹。新页面直接复用 `.btn` 或 `.motion-choice` 即可，无需另挂监听器。给表格或卡片添加入场动效时，避免在包含固定定位弹窗的页面根节点上做位移。

预览弹窗先在点击回调里用 `dialogOrigin(event)` 获取起点，再将返回值绑定给遮罩的 `--motion-dialog-from`。原生对话框用 `v-if` 控制挂载，监听取消和关闭事件，并在 `after-leave` 恢复触发按钮焦点。普通表单优先复用 BaseDialog。
