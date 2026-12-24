<template>
  <Header :user="currentUser"/>
  <div class="space-y-4  flex flex-col p-4 my-4 dark:bg-neutral-800">
    <div class="flex flex-col items-end text-xs text-gray-400">
      <div v-if="version" class="w-32">版本号: {{ version }}</div>
      <div v-if="commitId" class="w-32">commitId: {{ commitId }}</div>
    </div>
    <UFormGroup label="管理员账号" name="adminUserName" :ui="{label:{base:'font-bold'}}">
      <UInput v-model="state.adminUserName"/>
    </UFormGroup>
    <UFormGroup label="网站标题" name="title" :ui="{label:{base:'font-bold'}}">
      <UInput v-model="state.title"/>
    </UFormGroup>
    <UFormGroup label="Favicon" name="favicon"
                :ui="{label:{base:'font-bold'}}">
      <UInput type="file" size="sm" icon="i-heroicons-folder" accept="image/*" @change="uploadFavicon"/>
      <div class="text-gray-500 text-sm my-2">或者输入在线地址</div>
      <UInput v-model="state.favicon" class="mb-2"/>
      <UAvatar :src="assetUrl(state.favicon)"/>
    </UFormGroup>
    <UFormGroup label="首页是否自动加载下一页" name="enableAutoLoadNextPage" :ui="{label:{base:'font-bold'}}">
      <UToggle v-model="state.enableAutoLoadNextPage"/>
    </UFormGroup>
    <UFormGroup label="是否启用评论" name="enableComment" :ui="{label:{base:'font-bold'}}">
      <UToggle v-model="state.enableComment"/>
    </UFormGroup>
    <UFormGroup label="是否开启注册用户" name="enableRegister" :ui="{label:{base:'font-bold'}}">
      <UToggle v-model="state.enableRegister"/>
    </UFormGroup>
    <UFormGroup label="备案号" name="beiAnNo" :ui="{label:{base:'font-bold'}}">
      <UInput v-model="state.beiAnNo" placeholder="没有可以不填写"/>
    </UFormGroup>
    <UFormGroup label="自定义CSS" name="css" :ui="{label:{base:'font-bold'}}">
      <UTextarea v-model="state.css" :rows="5"/>
    </UFormGroup>
    <UFormGroup label="自定义JS" name="js" :ui="{label:{base:'font-bold'}}">
      <UTextarea v-model="state.js" :rows="5"/>
    </UFormGroup>
    <UFormGroup label="自定义RSS" name="rss" :ui="{label:{base:'font-bold'}}">
      <UTextarea v-model="state.rss" :rows="1"  placeholder="留空使用默认配置"/>
    </UFormGroup>
    <UFormGroup label="评论最大字数" name="maxCommentLength" :ui="{label:{base:'font-bold'}}">
      <UInput v-model.number="state.maxCommentLength"/>
    </UFormGroup>
    <UFormGroup label="发言最大高度(单位px,填0时则不限制高度)" name="memoMaxHeight" :ui="{label:{base:'font-bold'}}">
      <UInput v-model.number="state.memoMaxHeight"/>
    </UFormGroup>
    <UFormGroup label="评论排序方式(按日期)" name="commentOrder" :ui="{label:{base:'font-bold'}}">
      <USelectMenu v-model="state.commentOrder"
                   :options="[{label:'倒序,越晚发布越靠前',value:'desc'},{label:'正序,越早发布越靠前',value:'asc'}]"
                   value-attribute="value" option-attribute="label"></USelectMenu>
    </UFormGroup>
    <UFormGroup label="日期格式" name="timeFormat" :ui="{label:{base:'font-bold'}}">
      <USelectMenu v-model="state.timeFormat"
                   :options="[{label:'几分钟前',value:'timeAgo'},{label:$dayjs().format('YYYY-MM-DD HH:mm'),value:'time'}]"
                   value-attribute="value" option-attribute="label"></USelectMenu>
    </UFormGroup>
      <UFormGroup label="是否启用Google Recaptcha" name="enableGoogleRecaptcha" :ui="{label:{base:'font-bold'}}">
        <UToggle v-model="state.enableGoogleRecaptcha"/>
      </UFormGroup>
      <template v-if="state.enableGoogleRecaptcha">
        <UFormGroup label="SiteKey" name="googleSiteKey" :ui="{label:{base:'font-bold'}}">
          <UInput v-model="state.googleSiteKey"/>
        </UFormGroup>
        <UFormGroup label="SecretKey" name="googleSecretKey" :ui="{label:{base:'font-bold'}}">
          <UInput v-model="state.googleSecretKey"/>
        </UFormGroup>
      </template>
      <UFormGroup label="是否启用S3存储" name="s3" :ui="{label:{base:'font-bold'}}">
        <UToggle v-model="state.enableS3"/>
      </UFormGroup>
      <template v-if="state.enableS3">
        <UFormGroup label="Bucket 域名（资源访问地址）" name="domain" :ui="{label:{base:'font-bold'}}">
          <UInput v-model="state.s3.domain" placeholder="https://moments-test-bucket.oss-cn-hangzhou.aliyuncs.com" />
        </UFormGroup>
        <UFormGroup label="Endpoint 地址" name="endpoint" :ui="{label:{base:'font-bold'}}">
          <UInput v-model="state.s3.endpoint" placeholder="https://oss-cn-hangzhou.aliyuncs.com" />
        </UFormGroup>
        <UFormGroup label="Bucket 名称" name="bucket" :ui="{label:{base:'font-bold'}}">
          <UInput v-model="state.s3.bucket" placeholder="moments-test-bucket" />
        </UFormGroup>
        <UFormGroup label="Bucket 地区" name="region" :ui="{label:{base:'font-bold'}}">
          <UInput v-model="state.s3.region" placeholder="oss-cn-hangzhou" />
        </UFormGroup>
        <UFormGroup label="AccessKey" name="accessKey" :ui="{label:{base:'font-bold'}}">
          <UInput v-model="state.s3.accessKey"/>
        </UFormGroup>
        <UFormGroup label="SecretKey" name="secretKey" :ui="{label:{base:'font-bold'}}">
          <UInput v-model="state.s3.secretKey"/>
        </UFormGroup>
        <UFormGroup label="图片后缀（在访问缩略图时会追加在图片地址后）" name="thumbnailSuffix" :ui="{label:{base:'font-bold'}}">
          <UInput v-model="state.s3.thumbnailSuffix"/>
        </UFormGroup>
      </template>
      <UFormGroup label="是否启用邮件通知" name="enableEmail" :ui="{label:{base:'font-bold'}}">
      <UToggle v-model="state.enableEmail"/>
      </UFormGroup>
      <template v-if="state.enableEmail">
      <UFormGroup label="smtp服务器" name="smtpHost" :ui="{label:{base:'font-bold'}}">
        <UInput v-model="state.smtpHost" placeholder="smtp.qq.com"/>
      </UFormGroup>
      <UFormGroup label="smtp端口" name="smtpPort" :ui="{label:{base:'font-bold'}}">
        <UInput v-model="state.smtpPort" placeholder="465"/>
      </UFormGroup>
      <UFormGroup label="smtp用户名" name="smtpUsername" :ui="{label:{base:'font-bold'}}">
        <UInput v-model="state.smtpUsername" placeholder="******@qq.com"/>
      </UFormGroup>
      <UFormGroup label="smtp密码/授权码" name="smtpPassword" :ui="{label:{base:'font-bold'}}">
        <UInput v-model="state.smtpPassword" type="password"/>
      </UFormGroup>
      </template>

    <!--
      定时备份（v26）：配置存在 SysConfig 里，点「保存」生效。
      备份 = 全量 + 增量链：第一次（或距上次全量超过 7 天）出全量包，
      之后每次只打包「上次之后新增/改过的文件」，数据量再大也不用每次全拷。
      zip 落在容器挂载的备份目录（即 docker-compose 里的 MOMENTS_BACKUP_DIR）。
    -->
    <div class="rounded-lg border border-gray-200 dark:border-neutral-700 p-3 space-y-3">
      <p class="font-bold">定时备份</p>
      <!--
        v32 修「旁边没有开关」：
        这里原来写的是 <USwitch>，但 Nuxt UI 2.x 的组件名是 UToggle
        （Switch 是 Nuxt UI 3 才改的名字）。名字对不上，Vue 找不到这个组件，
        就把整块当成未知标签丢掉 —— 渲染出来只有「启用定时备份」这行字，
        右边一片空白。状态文字照旧显示"已启用"，看着就像"默认开了但没开关"。
        改成 UToggle；顺便整行可点，手指不用非得戳中小小的开关。
      -->
      <div
        class="flex items-center justify-between gap-3 rounded bg-gray-50 dark:bg-neutral-900 px-3 py-2 cursor-pointer select-none"
        @click="state.backupEnabled = !state.backupEnabled"
      >
        <div class="min-w-0">
          <p class="text-sm font-bold">启用定时备份</p>
          <p class="text-xs" :class="state.backupEnabled ? 'text-green-600' : 'text-gray-400'">
            {{ state.backupEnabled ? '已开启 · 到点自动备份' : '已关闭 · 只用上面两个手动按钮' }}
          </p>
        </div>
        <UToggle
          v-model="state.backupEnabled"
          size="lg"
          class="shrink-0 pointer-events-none"
        />
      </div>
      <!-- v26：配置项不折叠；v27：也不再用 pointer-events-none 禁用 ——
           之前那样做，用户在 App 里点「备份周期/几点执行」毫无反应，看着像按钮坏了。
           现在全部可点，只是不开开关时定时任务不跑，并给一行明确提示。 -->
      <div :class="state.backupEnabled ? '' : 'opacity-70'">
        <UFormGroup label="备份周期" :ui="{label:{base:'font-bold'}}">
          <USelectMenu
            v-model="state.backupCycle"
            :options="[
              { label: '每天', value: 'daily' },
              { label: '每周', value: 'weekly' },
            ]"
            value-attribute="value"
            option-attribute="label"
          />
        </UFormGroup>
        <UFormGroup v-if="state.backupCycle === 'weekly'" label="星期几" :ui="{label:{base:'font-bold'}}">
          <USelectMenu
            v-model="state.backupWeekday"
            :options="[
              { label: '周日', value: 0 },
              { label: '周一', value: 1 },
              { label: '周二', value: 2 },
              { label: '周三', value: 3 },
              { label: '周四', value: 4 },
              { label: '周五', value: 5 },
              { label: '周六', value: 6 },
            ]"
            value-attribute="value"
            option-attribute="label"
          />
        </UFormGroup>
        <UFormGroup label="几点执行" :ui="{label:{base:'font-bold'}}">
          <USelectMenu
            v-model="state.backupHour"
            :options="Array.from({ length: 24 }, (_, i) => ({ label: `${String(i).padStart(2, '0')}:00`, value: i }))"
            value-attribute="value"
            option-attribute="label"
          />
        </UFormGroup>
        <!--
          v33：定时备份也支持选全量/增量。
          「自动」= 现在这套逻辑：没有全量基座（或基座超过 7 天）就出全量，
          否则出增量。硬选「全量」每天整包拷一遍，数据量大时会明显变慢。
        -->
        <UFormGroup label="备份类型" :ui="{label:{base:'font-bold'}}">
          <template #hint>
            <span class="text-xs text-gray-400">全量最稳但最慢；增量快，依赖上一次全量</span>
          </template>
          <USelectMenu
            v-model="state.backupKind"
            :options="[
              { label: '自动（首次全量，之后增量）', value: 'auto' },
              { label: '每次全量', value: 'full' },
              { label: '只做增量', value: 'inc' },
            ]"
            value-attribute="value"
            option-attribute="label"
          />
        </UFormGroup>
        <div class="rounded bg-gray-50 dark:bg-neutral-900 p-2 text-xs text-gray-500 leading-relaxed">
          <span class="font-bold">保留策略：</span>滚动保留 <span class="font-bold">3 个还原节点</span>
          （近一天 / 每 3 天 / 每周≈7 天前），新备份会自动覆盖同档位里更旧的备份，不会无限增长。
        </div>
      </div>

      <!-- v33：把「后端到底会不会跑、下次什么时候跑」直接摊开，别让人猜 -->
      <div v-if="lastSched" class="rounded bg-gray-50 dark:bg-neutral-900 p-2 text-xs space-y-0.5">
        <p>
          <span class="font-bold">调度状态：</span>
          <span :class="lastSched.enabled ? 'text-green-600' : 'text-amber-600'">
            {{ lastSched.enabled ? '已开启' : '已关闭' }}
          </span>
          <span class="text-gray-500">
            · {{ lastSched.kindLabel }} · 每{{ lastSched.cycle === 'weekly' ? weekdayName(lastSched.weekday) : '天' }}
            {{ String(lastSched.hour).padStart(2, '0') }}:00
          </span>
        </p>
        <p class="text-gray-500">
          上次备份：{{ lastSched.lastRun || '还没有' }}
          <span v-if="lastSched.enabled" class="ml-1">· 下次预计：{{ lastSched.nextRun }}</span>
        </p>
      </div>

      <p class="text-xs" :class="state.backupEnabled ? 'text-green-600' : 'text-amber-600'">
        {{ state.backupEnabled
          ? '定时备份已启用：按上面的周期自动执行（改完记得点最下面的「保存」）'
          : '定时备份未启用：上面的选项可以随便改，打开开关并点「保存」后才会自动执行；手动备份按钮任何时候都能用' }}
      </p>

      <div class="flex gap-2">
        <!--
          v28：两个按钮各自 loading。
          之前共用一个 backingUp，点「增量」时两个都转圈，
          用户会以为"点哪个哪个转"，分不清到底在跑哪一个。
        -->
        <UButton
          class="justify-center flex-1"
          :loading="backingUpKind === 'inc'"
          :disabled="backingUpKind === 'full'"
          @click="() => backupNow(false)"
        >
          立即备份（增量）
        </UButton>
        <UButton
          class="justify-center flex-1"
          color="gray"
          :loading="backingUpKind === 'full'"
          :disabled="backingUpKind === 'inc'"
          @click="() => backupNow(true)"
        >
          强制全量备份
        </UButton>
      </div>

      <!-- 备份目录里已有的包，倒序最近 8 份 -->
      <div v-if="backupItems.length" class="rounded bg-gray-50 dark:bg-neutral-900 p-2">
        <p class="text-xs text-gray-500 mb-1">
          备份目录：{{ backupDir }} · 下次备份将生成<span class="font-bold">{{ backupNextKind === 'full' ? '全量' : '增量' }}</span>包
        </p>
        <ul class="text-xs space-y-1">
          <li v-for="b in backupItems.slice(-8).reverse()" :key="b.name" class="flex justify-between gap-2 items-center">
            <span class="truncate">
              {{ b.time }}
              <span v-if="b.tierName" class="ml-1 px-1 rounded bg-teal-100 text-teal-700 text-[10px]">{{ b.tierName }}</span>
            </span>
            <span class="shrink-0" :class="b.kind === 'full' ? 'text-orange-500' : 'text-sky-500'">
              {{ b.kind === 'full' ? '全量' : '增量' }} {{ (b.size / 1024 / 1024).toFixed(1) }}MB
            </span>
          </li>
        </ul>
      </div>
      <p v-else class="text-xs text-gray-400">
        还没有备份。第一次会生成全量包，之后都是增量包（只含新增/改动的文件）。
      </p>

      <!-- ===== 备份还原（v27）：跟备份放在同一块，对照着用 ===== -->
      <div class="rounded-lg border border-red-200 dark:border-red-900 p-2 space-y-2">
        <p class="font-bold text-sm">备份还原</p>
        <p class="text-xs text-gray-500">
          选一个备份节点，一键把当前容器的数据整体回到那个时刻（数据库 + 上传文件），不用进服务器敲命令。
        </p>
        <USelectMenu
          v-model="restoreTarget"
          :options="restoreOptions"
          value-attribute="value"
          option-attribute="label"
          :searchable="true"
          placeholder="选择还原节点（日期 · 类型 · 大小）"
          :ui="{ container: 'w-full' }"
        />
        <p v-if="!backupItems.length" class="text-xs text-amber-600">
          当前没有任何备份节点，无法还原。请先做一次备份。
        </p>
        <UButton color="red" class="justify-center w-full" :disabled="!restoreTarget || restoring" @click="askRestore">
          还原到所选节点
        </UButton>

        <!-- 还原进度 -->
        <div v-if="restoring" class="rounded bg-red-50 dark:bg-red-950 p-2 text-xs text-red-600 space-y-1">
          <p class="font-bold">正在还原，请不要关闭页面…</p>
          <p v-for="(s, i) in restoreSteps" :key="i" :class="i <= restoreStep ? 'text-red-600' : 'text-gray-400'">
            {{ i < restoreStep ? '✓' : i === restoreStep ? '▸' : '·' }} {{ s }}
          </p>
        </div>

        <!-- 还原摘要 -->
        <div v-if="restoreResult" class="rounded bg-green-50 dark:bg-green-950 p-2 text-xs space-y-1">
          <p class="font-bold text-green-700 dark:text-green-400">还原完成 ✓</p>
          <p>节点：{{ restoreResult.nodeTime }}（{{ restoreResult.kind === 'full' ? '全量' : '增量' }}）</p>
          <p>回放的包：{{ (restoreResult.zips || []).join(' → ') }}</p>
          <p>
            上传文件：新增 {{ restoreResult.filesAdded }} / 覆盖 {{ restoreResult.filesOverwritten }} /
            删除 {{ restoreResult.filesDeleted }}，现有 {{ restoreResult.uploadTotal }} 个
          </p>
          <p>数据表：{{ (restoreResult.tables || []).map((t: any) => `${t.name} ${t.rows}`).join('、') }}</p>
          <p>耗时：{{ restoreResult.elapsedMs }} ms</p>
          <p v-if="restoreResult.safetyDb" class="text-gray-500">还原前的数据库已另存为 {{ restoreResult.safetyDb }}</p>
          <p class="text-gray-500">{{ restoreResult.note }}</p>
        </div>

        <!--
          v28：撤销上一次还原。
          以前只告诉用户「另存了一份 pre-restore」，却没给用它的入口，
          等于白存。这里补一个按钮，并明确写清：只回滚数据库，不动图片视频。
        -->
        <div v-if="lastSafety" class="rounded border border-red-200 dark:border-red-900 p-2 text-xs space-y-2">
          <p class="font-bold text-red-600 dark:text-red-400">还原错了？可以撤销</p>
          <p class="text-gray-600 dark:text-gray-300">
            系统在每次还原前都存了一份数据库快照：<span class="font-bold">{{ lastSafety }}</span>
          </p>
          <!--
            v32：原来用 color="amber" variant="soft"，浅底浅字，跟说明文字糊在一起，
            用户根本看不出这是能点的按钮。改成实心红色，和上面「还原到所选节点」同一套。
          -->
          <UButton
            color="red"
            class="justify-center w-full"
            :loading="undoing"
            @click="askUndo"
          >
            撤销上一次还原
          </UButton>
          <p class="text-red-600 dark:text-red-400">
            注意：撤销<span class="font-bold">只把数据库退回去</span>，已经还原过的上传图片和视频不会跟着退回。
          </p>
        </div>
      </div>
    </div>

    <UButton class="justify-center" color="red" @click="openCleanMemo">清理朋友圈</UButton>
    <UButton class="justify-center" @click="save">保存</UButton>
  </div>

  <!-- ===== 清理朋友圈：用户 + 日期范围，先预览再确认 ===== -->
  <UModal
    v-model="showCleanModal"
    :ui="{
      container:
        'flex justify-center items-center backdrop-blur',
    }"
  >
    <div class="p-4 bg-white dark:bg-neutral-800 rounded-lg shadow-md w-[92vw] max-w-[560px] max-h-[80vh] overflow-auto">
      <p class="text-lg font-bold mb-3 text-red-500">清理朋友圈</p>

      <UFormGroup label="选择用户" :ui="{label:{base:'font-bold'}}">
        <USelectMenu
          v-model="cleanUser"
          :options="cleanUsers"
          value-attribute="value"
          option-attribute="label"
          placeholder="选择要清理的用户"
        />
      </UFormGroup>

      <UFormGroup label="日期模式" class="mt-3" :ui="{label:{base:'font-bold'}}">
        <USelectMenu
          v-model="cleanMode"
          :options="cleanModes"
          value-attribute="value"
          option-attribute="label"
        />
      </UFormGroup>

      <UFormGroup
        :label="cleanMode === 'before' ? '清理该日期之前（含当天）' : cleanMode === 'date' ? '清理该日期当天' : '开始日期'"
        class="mt-3"
        :ui="{label:{base:'font-bold'}}"
      >
        <DatePicker v-model="cleanD1" mode="date" is24hr :masks="{ input: 'YYYY-MM-DD' }" />
      </UFormGroup>

      <UFormGroup
        v-if="cleanMode === 'between'"
        label="结束日期（含当天）"
        class="mt-3"
        :ui="{label:{base:'font-bold'}}"
      >
        <DatePicker v-model="cleanD2" mode="date" is24hr :masks="{ input: 'YYYY-MM-DD' }" />
      </UFormGroup>

      <!-- 预览结果：数量 + 最近 20 条，确认要删的是这些再动手 -->
      <div v-if="cleanPreview" class="mt-3 rounded-lg bg-gray-50 dark:bg-neutral-900 p-3">
        <p class="font-bold text-red-500">
          将删除 <span class="text-lg">{{ cleanPreview.count }}</span> 条朋友圈（含评论、点赞与上传文件）
        </p>
        <ul class="mt-2 space-y-1 text-xs text-gray-500 max-h-40 overflow-auto">
          <li v-for="it in cleanPreview.items" :key="it.id" class="truncate">
            [{{ it.time }}] {{ it.content || '（无文字）' }}
          </li>
        </ul>
        <label class="flex items-start gap-2 mt-3 text-xs cursor-pointer">
          <input v-model="cleanSweep" type="checkbox" class="mt-0.5" />
          <span>
            同时清理 upload 里无人引用的历史残留文件
            <template v-if="cleanPreview.orphans">（当前约 {{ cleanPreview.orphans }} 个）</template>
            <br />
            <span class="text-gray-400">头像/封面目录和 24 小时内新传的文件不会动</span>
          </span>
        </label>
      </div>

      <div class="flex justify-end gap-2 mt-4">
        <UButton color="white" @click="showCleanModal = false">取消</UButton>
        <UButton :loading="cleanLoading" @click="previewClean">查询将被清理的内容</UButton>
        <UButton color="red" :disabled="!cleanPreview || cleanPreview.count === 0" :loading="cleanRunning" @click="confirmClean">
          确认删除
        </UButton>
      </div>

      <p class="text-xs text-gray-400 mt-3">
        日期都是闭区间（含指定当天）。删除不可恢复，建议先在上方「定时备份」里备份一次。
        共用的图片（同一张被多条朋友圈引用）会保留，不会把别人那条变成裂图。
      </p>
    </div>
  </UModal>

  <!-- ===== 还原二次确认：覆盖是不可逆的，必须再点一次 ===== -->
  <UModal
    v-model="showRestoreModal"
    :ui="{ container: 'flex justify-center items-center backdrop-blur' }"
  >
    <div class="p-4 bg-white dark:bg-neutral-800 rounded-lg shadow-md w-[92vw] max-w-[520px]">
      <p class="text-lg font-bold text-red-500 mb-2">确认还原？</p>
      <div class="text-sm space-y-2">
        <p>
          将把当前数据整体回到
          <span class="font-bold">{{ backupItems.find((b) => b.name === restoreTarget)?.time }}</span>
          的备份节点。
        </p>
        <ul class="text-xs text-red-600 list-disc pl-5 space-y-1">
          <li>会<span class="font-bold">覆盖现有数据库</span>：这一步之后新增的朋友圈、评论、点赞都会消失。</li>
          <li>会<span class="font-bold">覆盖 / 删除 upload 里的上传文件</span>，与备份时间点对齐。</li>
          <li>用户密码、头像会回到备份时的状态，可能需要用当时的密码重新登录。</li>
          <li>系统配置（含本页的设置）不会回滚。</li>
          <li>还原前系统会自动把当前数据库另存一份 pre-restore 快照，但<span class="font-bold">上传文件不做备份</span>。</li>
        </ul>
        <p class="text-xs text-gray-500">建议先点上面的「立即备份」留一份当前状态，再还原。</p>
      </div>
      <div class="flex justify-end gap-2 mt-4">
        <UButton color="white" @click="showRestoreModal = false">取消</UButton>
        <UButton color="red" @click="doRestore">我已了解风险，确认还原</UButton>
      </div>
    </div>
  </UModal>

  <!-- ===== 撤销还原二次确认（v28） ===== -->
  <UModal
    v-model="showUndoModal"
    :ui="{ container: 'flex justify-center items-center backdrop-blur' }"
  >
    <div class="p-4 bg-white dark:bg-neutral-800 rounded-lg shadow-md w-[92vw] max-w-[480px]">
      <p class="text-lg font-bold text-red-600 mb-2">撤销上一次还原？</p>
      <div class="text-sm space-y-2">
        <p>将把数据库恢复到还原之前的状态（{{ lastSafety }}）。</p>
        <ul class="text-xs text-red-600 list-disc pl-5 space-y-1">
          <li><span class="font-bold">只还原数据库</span>：朋友圈、评论、点赞会回到还原前的样子。</li>
          <li><span class="font-bold">不会还原已上传的图片和视频</span>：文件保持现在（还原之后）的状态，可能出现图文对不上。</li>
          <li>撤销本身不会删除任何东西，可以再还原一次。</li>
        </ul>
      </div>
      <div class="flex justify-end gap-2 mt-4">
        <UButton color="white" @click="showUndoModal = false">取消</UButton>
        <UButton color="red" @click="doUndo">确认撤销</UButton>
      </div>
    </div>
  </UModal>

  <!-- ===== 旧版清理未引用文件：收进清理朋友圈弹窗的次要入口 ===== -->
  <UModal
    v-model="showCleanFileModal"
    :ui="{
      container:
        'flex justify-center items-center backdrop-blur',
    }"
  >
    <div class="p-4 bg-white dark:bg-neutral-800 rounded-lg shadow-md">
      <p class="text-lg font-bold mb-2">谨慎操作</p>
      <p class="text-gray-600 mb-4">确认要清理未使用的文件（图片、视频）吗？清理后，文件将被移动到 {uploadDir}/removed 目录下，请在检查后手动删除文件以释放空间。</p>
      <div class="flex justify-end gap-2 mt-4">
        <UButton color="white" @click="showCleanFileModal = false">取消</UButton>
        <UButton @click="cleanFile">确认清理</UButton>
      </div>
        </div>
  </UModal>
</template>

<script setup lang="ts">
import { assetUrl } from "~/utils";
import type {SysConfigVO, UserVO} from "~/types";
import {toast} from "vue-sonner";
import {useUpload} from "~/utils";
import { memoReloadEvent } from "~/event";

const currentUser = useState<UserVO>('userinfo')
const version = ref('')
const commitId = ref('')
const state = reactive({
  enableGoogleRecaptcha: false,
  googleSiteKey:"",
  googleSecretKey:"",
  enableAutoLoadNextPage: true,
  enableComment: true,
  enableRegister: true,
  maxCommentLength: 120,
  memoMaxHeight: 300,
  commentOrder: 'desc',
  timeFormat: 'timeAgo',
  adminUserName: "admin",
  title: "极简朋友圈",
  favicon: "/favicon.ico",
  beiAnNo: "",
  css: "",
  js: "",
  rss: "",
  enableS3: false,
  s3: {
    domain: "",
    bucket: "",
    region: "",
    accessKey: "",
    secretKey: "",
    endpoint: "",
    thumbnailSuffix: ""
  },
  enableEmail: false,
  smtpHost: "",
  smtpPort: "",
  smtpUsername: "",
  smtpPassword: "",
  // 定时备份（v25），与后端 FullSysConfigVO 同名
  backupEnabled: false,
  backupCycle: "daily",
  backupWeekday: 0,
  backupHour: 3,
  backupKeep: 10,
  // v33：定时备份类型 auto / full / inc
  backupKind: "auto",
})

const showCleanFileModal = ref<boolean>(false);

const reload = async () => {
  const res = await useMyFetch<SysConfigVO>('/sysConfig/getFull')
  if (res) {
    Object.assign(state, res)
    version.value = res.version
    commitId.value = res.commitId
  }
}

const save = async () => {
  await useMyFetch('/sysConfig/save', state)
  toast.success("保存成功")
  location.reload()
}

const uploadFavicon = async (files: FileList) => {
  for (let i = 0; i < files.length; i++) {
    if (files[i].type.indexOf("image") < 0){
      toast.error("只能上传图片");
      return
    }
  }
  const result = await useUpload(files, undefined, { scene: "favicon" })
  if (result.length) {
    toast.success("上传成功")
    state.favicon = result[0]
  }
}

const cleanFile = async () => {
  const res = await useMyFetch<{num: number}>('/file/clean', undefined)
  if (res) {
    toast.success(`成功清理 ${res.num} 个未使用的文件`)
    showCleanFileModal.value = false
  }
}

// ---------- 定时备份（v26：全量 + 增量链） ----------
// v28：按类型区分 loading，谁在跑谁转圈，别两个一起转
const backingUpKind = ref<'' | 'inc' | 'full'>('')
const backupDir = ref('')
const backupNextKind = ref<'full' | 'inc'>('full')
// v33：后端算好的调度状态（会不会跑、上次什么时候、下次预计什么时候）
type SchedInfo = {
  enabled: boolean
  cycle: string
  weekday: number
  hour: number
  kind: string
  kindLabel: string
  lastRun: string
  nextRun: string
}
const lastSched = ref<SchedInfo | null>(null)
const weekdayName = (d: number) =>
  ['周日', '周一', '周二', '周三', '周四', '周五', '周六'][d] || '周日'
type BackupItem = {
  name: string
  kind: string
  size: number
  time: string
  date?: string
  tier?: string
  tierName?: string
  node?: boolean
}
const backupItems = ref<BackupItem[]>([])

const loadBackupList = async () => {
  try {
    const res = await useMyFetch<{
      dir: string
      keep: number
      nextKind: 'full' | 'inc'
      policy?: string
      safety?: string
      sched?: SchedInfo
      items: BackupItem[]
    }>('/sysConfig/backupList', undefined)
    if (res) {
      backupDir.value = res.dir || ''
      backupNextKind.value = res.nextKind || 'full'
      backupItems.value = res.items || []
      lastSafety.value = res.safety || ''
      lastSched.value = res.sched || null
    }
  } catch {
    /* 列表拉不到不影响其它功能 */
  }
}

const backupNow = async (full: boolean) => {
  if (backingUpKind.value) return
  backingUpKind.value = full ? 'full' : 'inc'
  try {
    const res = await useMyFetch<{ name: string; kind: string; size: number }>(
      '/sysConfig/backupNow' + (full ? '?full=1' : ''),
      undefined,
    )
    const mb = res?.size ? (res.size / 1024 / 1024).toFixed(1) + 'MB' : ''
    toast.success(`备份完成（${res?.kind === 'full' ? '全量' : '增量'}）${mb}`)
    await loadBackupList()
  } catch (e: any) {
    toast.error(e?.message || '备份失败')
  } finally {
    backingUpKind.value = ''
  }
}

// ---------- 备份还原（v27） ----------
const restoreTarget = ref<string>('')
const showRestoreModal = ref(false)
const restoring = ref(false)
const restoreStep = ref(0)
const restoreResult = ref<any>(null)
// 还原前快照（撤销用）
const lastSafety = ref<string>('')
const showUndoModal = ref(false)
const undoing = ref(false)
const restoreSteps = [
  '解析备份链（全量 → 增量依次回放）',
  '把当前数据库另存为保命快照',
  '导入数据库（逐表覆盖）',
  '同步上传文件（覆盖 / 补齐 / 删除多余）',
  '生成操作摘要',
]
let restoreTimer: any = null

// 还原节点下拉：时间 · 类型 · 大小 · 档位
const restoreOptions = computed(() =>
  backupItems.value
    .slice()
    .reverse()
    .map((b) => ({
      label:
        `${b.time} · ${b.kind === 'full' ? '全量' : '增量'} · ${(b.size / 1024 / 1024).toFixed(1)}MB` +
        (b.tierName ? ` · ${b.tierName}` : ''),
      value: b.name,
    })),
)

const askRestore = () => {
  if (!restoreTarget.value) {
    toast.error('请先选择要还原的备份节点')
    return
  }
  showRestoreModal.value = true
}

const doRestore = async () => {
  const node = backupItems.value.find((b) => b.name === restoreTarget.value)
  if (!node) {
    toast.error('该日期没有可用的备份节点，请重新选择')
    return
  }
  showRestoreModal.value = false
  restoring.value = true
  restoreResult.value = null
  restoreStep.value = 0
  restoreTimer = setInterval(() => {
    if (restoreStep.value < restoreSteps.length - 2) restoreStep.value++
  }, 900)
  try {
    const res = await useMyFetch<any>('/sysConfig/restore?to=' + encodeURIComponent(node.name), undefined)
    restoreResult.value = res
    toast.success(`已还原到 ${node.time}`)
    memoReloadEvent.emit(0)
    await loadBackupList()
  } catch (e: any) {
    toast.error(e?.message || '还原失败')
  } finally {
    clearInterval(restoreTimer)
    restoring.value = false
    restoreStep.value = restoreSteps.length - 1
  }
}

// ---------- 撤销上一次还原（v28） ----------
const askUndo = () => {
  if (!lastSafety.value) {
    toast.error('还没有可撤销的还原记录')
    return
  }
  showUndoModal.value = true
}

const doUndo = async () => {
  showUndoModal.value = false
  undoing.value = true
  try {
    const res = await useMyFetch<{
      snapshot: string
      snapshotTime: string
      tables: Array<{ name: string; rows: number }>
      elapsedMs: number
      note: string
    }>('/sysConfig/undoRestore', undefined)
    toast.success(`已撤销还原（${res?.elapsedMs ?? 0}ms）`)
    memoReloadEvent.emit(0)
    await loadBackupList()
  } catch (e: any) {
    toast.error(e?.message || '撤销失败')
  } finally {
    undoing.value = false
  }
}

// ---------- 清理朋友圈 ----------
const showCleanModal = ref(false)
const cleanUsers = ref<Array<{ label: string; value: number }>>([])
const cleanUser = ref<number>(0)
const cleanMode = ref<'date' | 'before' | 'between'>('date')
const cleanD1 = ref(new Date())
const cleanD2 = ref(new Date())
const cleanPreview = ref<{ count: number; orphans?: number; items: Array<{ id: number; time: string; content: string }> } | null>(null)
const cleanLoading = ref(false)
const cleanRunning = ref(false)
const cleanSweep = ref(false)
const cleanModes = [
  { label: '清理指定用户在指定日期的朋友圈', value: 'date' },
  { label: '清理指定用户在该日期之前的朋友圈（含当天）', value: 'before' },
  { label: '清理指定用户在两段日期之间的朋友圈（含两端）', value: 'between' },
]

const openCleanMemo = async () => {
  showCleanModal.value = true
  cleanPreview.value = null
  if (!cleanUsers.value.length) {
    try {
      const list = await useMyFetch<Array<{ id: number; username: string; nickname: string }>>('/user/list', undefined)
      cleanUsers.value = (list || []).map((u) => ({
        label: u.nickname ? `${u.nickname}（${u.username}）` : u.username,
        value: u.id,
      }))
      if (cleanUsers.value.length && !cleanUser.value) {
        cleanUser.value = cleanUsers.value[0].value
      }
    } catch {
      toast.error('用户列表加载失败')
    }
  }
}

const fmtDay = (d: Date) => {
  const y = d.getFullYear()
  const m = String(d.getMonth() + 1).padStart(2, '0')
  const day = String(d.getDate()).padStart(2, '0')
  return `${y}-${m}-${day}`
}

const previewClean = async () => {
  if (!cleanUser.value) {
    toast.error('请先选择用户')
    return
  }
  cleanLoading.value = true
  try {
    const qs = new URLSearchParams({
      userId: String(cleanUser.value),
      mode: cleanMode.value,
      d1: fmtDay(cleanD1.value),
      d2: fmtDay(cleanD2.value),
      action: 'preview',
      sweep: '1',
    })
    const res = await useMyFetch<{ count: number; orphans?: number; items: Array<{ id: number; time: string; content: string }> }>(
      '/memo/adminClean?' + qs.toString(),
      undefined,
    )
    cleanPreview.value = res
  } catch (e: any) {
    toast.error(e?.message || '查询失败')
  } finally {
    cleanLoading.value = false
  }
}

const confirmClean = async () => {
  if (!cleanPreview.value || cleanRunning.value) return
  cleanRunning.value = true
  try {
    const qs = new URLSearchParams({
      userId: String(cleanUser.value),
      mode: cleanMode.value,
      d1: fmtDay(cleanD1.value),
      d2: fmtDay(cleanD2.value),
      action: 'run',
      sweep: cleanSweep.value ? '1' : '0',
    })
    const res = await useMyFetch<{ count: number; files: number; skipped: number; swept: number }>(
      '/memo/adminClean?' + qs.toString(),
      undefined,
    )
    const skipped = res?.skipped ? `，${res.skipped} 个被其它朋友圈共用已保留` : ''
    const swept = res?.swept ? `，顺带清扫残留 ${res.swept} 个` : ''
    toast.success(`已删除 ${res?.count ?? 0} 条朋友圈、${res?.files ?? 0} 个上传文件${skipped}${swept}`)
    cleanPreview.value = null
    showCleanModal.value = false
    memoReloadEvent.emit(0)
  } catch (e: any) {
    toast.error(e?.message || '删除失败')
  } finally {
    cleanRunning.value = false
  }
}

onMounted(async () => {
  await reload()
  await loadBackupList()
})

</script>

<style scoped>

</style>
