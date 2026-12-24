<script lang="ts">
  import type { MathMLNode } from '../lib/math';
  import MathNode from './MathNode.svelte';

  let { node }: { node: MathMLNode } = $props();
</script>

{#if node.tag === 'mi'}
  <mi mathvariant={node.variant}>{node.text}</mi>
{:else if node.tag === 'mn'}
  <mn mathvariant={node.variant}>{node.text}</mn>
{:else if node.tag === 'mo'}
  <mo>{node.text}</mo>
{:else if node.tag === 'mtext'}
  <mtext mathvariant={node.variant}>{node.text}</mtext>
{:else if node.tag === 'mrow'}
  <mrow>{#each node.children as child}<MathNode node={child} />{/each}</mrow>
{:else if node.tag === 'msqrt'}
  <msqrt>{#each node.children as child}<MathNode node={child} />{/each}</msqrt>
{:else if node.tag === 'mfrac'}
  <mfrac><MathNode node={node.children[0]} /><MathNode node={node.children[1]} /></mfrac>
{:else if node.tag === 'msup'}
  <msup><MathNode node={node.children[0]} /><MathNode node={node.children[1]} /></msup>
{:else if node.tag === 'msub'}
  <msub><MathNode node={node.children[0]} /><MathNode node={node.children[1]} /></msub>
{:else if node.tag === 'mover'}
  <mover><MathNode node={node.children[0]} /><MathNode node={node.children[1]} /></mover>
{:else if node.tag === 'munder'}
  <munder><MathNode node={node.children[0]} /><MathNode node={node.children[1]} /></munder>
{:else if node.tag === 'mroot'}
  <mroot><MathNode node={node.children[0]} /><MathNode node={node.children[1]} /></mroot>
{:else if node.tag === 'msubsup'}
  <msubsup><MathNode node={node.children[0]} /><MathNode node={node.children[1]} /><MathNode node={node.children[2]} /></msubsup>
{:else if node.tag === 'munderover'}
  <munderover><MathNode node={node.children[0]} /><MathNode node={node.children[1]} /><MathNode node={node.children[2]} /></munderover>
{:else if node.tag === 'mtable'}
  <mtable>
    {#each node.rows as row}
      <mtr>
        {#each row as cell}
          <mtd><MathNode node={cell} /></mtd>
        {/each}
      </mtr>
    {/each}
  </mtable>
{/if}
